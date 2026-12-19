// Stand-in for the egui2 bindings surface used by analysistest fixtures.
// The L1 detection is syntactic on the selector name + receiver ident — full
// import path is irrelevant.
package c

type LabelFluid struct{}

func (LabelFluid) Send() {}

func Label(text string) (l LabelFluid) { _ = text; return }

// Chain stands in for both the atom and the widget-text builder.
type Chain struct{}

func (inst Chain) Text(text string) Chain                                 { return inst }
func (inst Chain) BeginRichText(text string) Chain                        { return inst }
func (inst Chain) BeginRichTextColored(cl int, bk int, text string) Chain { return inst }
func (inst Chain) Strong() Chain                                          { return inst }
func (inst Chain) End() Chain                                             { return inst }
func (inst Chain) Keep() Chain                                            { return inst }

func Atoms() (a Chain)      { return }
func WidgetText() (w Chain) { return }

func Button(id int, atoms Chain)                   {}
func MenuButton(atoms Chain)                       {}
func CollapsingHeader(id int, label Chain)         {}
func Window(id int, label Chain)                   {}
func Checkbox(id int, checked bool, text string)   {}
func ComboBox(id int, label Chain, selected Chain) {}
