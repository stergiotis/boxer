package definition

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir/idl"
)

func definitionsEvaluated() (evaluated []*ir.BuilderFactoryNode) {
	evaluated = make([]*ir.BuilderFactoryNode, 0, 16)
	// A plain-text atom inside an unclosed rich segment means the caller
	// skipped endRichText. The loop closes the segment itself and takes Text's
	// argument, so the content is kept and the outer loop stays byte-aligned.
	// Any other out-of-scope method also ends the segment, without that
	// guarantee if it carries arguments. The exported Go API cannot write
	// either; the arms guard hand-written streams.
	richTextLoopRust := func(initExpr string, loopName string) *templatedRustClientCode {
		return rustClientCode(`
{
let mut rt = ` + initExpr + `;
loop {
    let (m2, _) = self.read_from_repr(AtomsBuilderMethodId::from_repr)?;
    match m2 {
        AtomsBuilderMethodId::EndRichText => {
            {{AtomsRegister0Reference}}.push_right(rt);
            break;
        }
        AtomsBuilderMethodId::Size => {
            let sz = self.io.read_plain_f32()?;
            rt = rt.size(sz);
        }
        AtomsBuilderMethodId::ExtraLetterSpacing => {
            let sp = self.io.read_plain_f32()?;
            rt = rt.extra_letter_spacing(sp);
        }
        AtomsBuilderMethodId::LineHeight => {
            let lh = self.io.read_plain_f32()?;
            rt = rt.line_height(Some(lh));
        }
        AtomsBuilderMethodId::LineHeightDefault => {
            rt = rt.line_height(None);
        }
        AtomsBuilderMethodId::Heading => { rt = rt.heading(); }
        AtomsBuilderMethodId::Monospace => { rt = rt.monospace(); }
        AtomsBuilderMethodId::Code => { rt = rt.code(); }
        AtomsBuilderMethodId::Strong => { rt = rt.strong(); }
        AtomsBuilderMethodId::Bold => { rt = rt.family(imzero2_egui::style::tokens::typography::bold_family()); }
        AtomsBuilderMethodId::Weak => { rt = rt.weak(); }
        AtomsBuilderMethodId::Underline => { rt = rt.underline(); }
        AtomsBuilderMethodId::Strikethrough => { rt = rt.strikethrough(); }
        AtomsBuilderMethodId::Italics => { rt = rt.italics(); }
        AtomsBuilderMethodId::Small => { rt = rt.small(); }
        AtomsBuilderMethodId::SmallRaised => { rt = rt.small_raised(); }
        AtomsBuilderMethodId::Raised => { rt = rt.raised(); }
        AtomsBuilderMethodId::TextStyleName => {
            let name = self.io.read_plain_s()?;
            rt = rt.text_style(egui::TextStyle::Name(name.into()));
        }
        AtomsBuilderMethodId::Text => {
            {{AtomsRegister0Reference}}.push_right(rt);
            let v = self.io.read_plain_s()?;
            {{AtomsRegister0Reference}}.push_right(v);
            break;
        }
        _ => {
            {{AtomsRegister0Reference}}.push_right(rt);
            tracing::warn!("unexpected method {:?} inside ` + loopName + ` sub-loop — closing segment", m2);
            break;
        }
    }
}
}
`)
	}
	richTextInnerLoop := richTextLoopRust("egui::RichText::new(val)", "richText")
	richTextColoredInnerLoop := richTextLoopRust("egui::RichText::new(val).color(cl).background_color(bk)", "richTextColored")
	richTextStyleWarn := rustClientCode(`tracing::warn!("rich text style method called outside richText/endRichText scope, ignoring");
`)
	// For methods with args: the code generator reads the arg before our custom code,
	// so we only need to emit the warning (arg is already consumed into a local variable).
	richTextStyleWarnWithArg := richTextStyleWarn

	evaluated = append(evaluated, idl.NewBuilderFactoryNode("atoms").
		AddMethods(idl.NewMethodBuilder().
			BeginMethod("text").Arg("val", ctabb.S).CodeClientRust(rustClientCode("{{AtomsRegister0Reference}}.push_right(val);\n")).EndMethod().
			// RichText sub-protocol: richText(text) starts inner loop, endRichText terminates it.
			// Every method below is .Unexported() so it emits a lower-camel Go
			// name callable only from inside the bindings package. Public code
			// must go through the hand-written RichTextScope (BeginRichText /
			// StyledText / DisplayRichText), which balances the richText…endRichText
			// pair for you. That makes an unbalanced chain — the classic
			// `Atoms().RichTextColored(...).Text(...)` FFI-desync footgun — a
			// compile error instead of a runtime crash. The opcode enums and wire
			// format are unchanged; only the Go method visibility differs.
			BeginMethod("richText").Unexported().Arg("val", ctabb.S).CodeClientRust(richTextInnerLoop).EndMethod().
			BeginMethod("richTextColored").Unexported().EvaluatedArg("cl", structColor32()).AsColor().EvaluatedArg("bk", structColor32()).AsColor().Arg("val", ctabb.S).CodeClientRust(richTextColoredInnerLoop).EndMethod().
			BeginMethod("endRichText").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			// Style methods — only meaningful inside richText/endRichText; warn if used in outer loop
			BeginMethod("size").Unexported().Arg("sz", ctabb.F32).CodeClientRust(richTextStyleWarnWithArg).EndMethod().
			BeginMethod("extraLetterSpacing").Unexported().Arg("sp", ctabb.F32).CodeClientRust(richTextStyleWarnWithArg).EndMethod().
			BeginMethod("lineHeight").Unexported().Arg("lh", ctabb.F32).CodeClientRust(richTextStyleWarnWithArg).EndMethod().
			BeginMethod("lineHeightDefault").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("heading").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("monospace").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("code").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("strong").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			// Sets the segment in the host's bold face (typography::FAMILY_BOLD):
			// egui has no weight, so bold is a family. Independent of strong,
			// which is the colour; a heading takes both, an inline strong run
			// the weight alone.
			BeginMethod("bold").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("weak").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("underline").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("strikethrough").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("italics").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("small").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("smallRaised").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("raised").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			// Selects a custom TextStyle::Name slot — most commonly the
			// IDS "ids-display" / "ids-micro" tiers bound by the Rust
			// apply path (ADR-0030 §SD3). Built-in tiers (Heading/Body/
			// Small/Monospace/Button) stay on their dedicated methods.
			BeginMethod("textStyleName").Unexported().Arg("name", ctabb.S).CodeClientRust(richTextStyleWarnWithArg).EndMethod().
			// ShrinkLast: where the widget wraps or truncates, the segment
			// just added gives way. egui lets one segment do so, and picks
			// the first when none is named: a title followed by a note then
			// loses the title.
			BeginMethod("shrinkLast").CodeClientRust(rustClientCode("let last = {{AtomsRegister0Reference}}.len();\nfor (k, atom) in {{AtomsRegister0Reference}}.iter_mut().enumerate() { atom.shrink = k + 1 == last; }\n")).EndMethod().
			Build()...).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithSettingRetained(true).
		WithReturnType(structAtoms()).
		Build())
	evaluated = append(evaluated, idl.NewBuilderFactoryNode("widgetText").
		AddMethods(idl.NewMethodBuilder().
			BeginMethod("text").Arg("val", ctabb.S).CodeClientRust(rustClientCode("{{WidgetTextRegister0Reference}} = egui::WidgetText::Text(val);\n")).EndMethod().
			Build()...).
		WithConstructionCodeClientRust(ir.EmptyCode).
		WithSettingRetained(true).
		WithReturnType(structWidgetText()).
		Build())
	return
}
