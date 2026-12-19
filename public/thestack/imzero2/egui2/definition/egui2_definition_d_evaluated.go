package definition

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir/idl"
)

func definitionsEvaluated() (evaluated []*ir.BuilderFactoryNode) {
	evaluated = make([]*ir.BuilderFactoryNode, 0, 16)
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
	richTextStyleWarnWithArg := richTextStyleWarn

	evaluated = append(evaluated, idl.NewBuilderFactoryNode("atoms").
		AddMethods(idl.NewMethodBuilder().
			BeginMethod("text").Arg("val", ctabb.S).CodeClientRust(rustClientCode("{{AtomsRegister0Reference}}.push_right(val);\n")).EndMethod().
			BeginMethod("richText").Unexported().Arg("val", ctabb.S).CodeClientRust(richTextInnerLoop).EndMethod().
			BeginMethod("richTextColored").Unexported().EvaluatedArg("cl", structColor32()).AsColor().EvaluatedArg("bk", structColor32()).AsColor().Arg("val", ctabb.S).CodeClientRust(richTextColoredInnerLoop).EndMethod().
			BeginMethod("endRichText").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("size").Unexported().Arg("sz", ctabb.F32).CodeClientRust(richTextStyleWarnWithArg).EndMethod().
			BeginMethod("extraLetterSpacing").Unexported().Arg("sp", ctabb.F32).CodeClientRust(richTextStyleWarnWithArg).EndMethod().
			BeginMethod("lineHeight").Unexported().Arg("lh", ctabb.F32).CodeClientRust(richTextStyleWarnWithArg).EndMethod().
			BeginMethod("lineHeightDefault").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("heading").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("monospace").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("code").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("strong").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("bold").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("weak").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("underline").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("strikethrough").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("italics").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("small").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("smallRaised").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("raised").Unexported().CodeClientRust(richTextStyleWarn).EndMethod().
			BeginMethod("textStyleName").Unexported().Arg("name", ctabb.S).CodeClientRust(richTextStyleWarnWithArg).EndMethod().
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
