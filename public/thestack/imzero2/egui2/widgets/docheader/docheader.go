// Package docheader draws what the windows minted from a document share
// (ADR-0415 §SD6): the row that says where the document came from and
// offers its two ways out, and the view of the document itself. It is an
// immediate-mode widget (ADR-0267) and keeps no state: whether the
// definition is open is the host's, and so is the hand-over a click asks
// for. A click is reported the frame after it happened.
//
// One package so that a person who has read one minted window can read the
// next: the same words, in the same order, whichever family minted it.
//
//   - [Render] draws the header into the row the host has open: the
//     Definition toggle, "Open in <base tool>" and the provenance.
//   - [RenderDefinition] draws the document read-only: where it came from,
//     its body, then its frontmatter.
//   - [RenderDrawer] is the right-hand panel a window without a dock shows
//     the definition in.
package docheader

import (
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
)

// The words every minted window uses.
const (
	// LabelDefinition names the view of the document, on its toggle, its
	// tab and its drawer.
	LabelDefinition = "Definition"
	// LabelOpening is what the hand-over reads while its request is out.
	LabelOpening = "Opening…"
	// TipDefinition says what the definition is.
	TipDefinition = "The document this window was made from, read-only."
	// TipProvenance says how to read the provenance.
	TipProvenance = "Where this window's document comes from: the book and the file in it, or the store."

	defaultScope   = "docheader"
	defaultDrawerW = 380
)

// OpenLabel is the hand-over's label for the base tool named tool.
func OpenLabel(tool string) (label string) { return "Open in " + tool }

// Input is the header of one minted window.
type Input struct {
	Ids *c.WidgetIdStack
	// ScopeKey tells two headers under one stack apart; empty takes the
	// package's.
	ScopeKey string
	// Provenance is where the document came from, as the catalog words it;
	// empty draws none.
	Provenance string
	// BaseTool names the tool the document opens in, as the button says it
	// ("play", "notebook"); empty offers no hand-over, which is right for
	// a family whose base tool keeps no documents and for a host that
	// cannot open a window.
	BaseTool string
	// OpenTip says what the hand-over carries; empty takes a default.
	OpenTip string
	// Opening says a hand-over is in flight: the button reads
	// [LabelOpening] and does not take a click.
	Opening bool
	// Definition offers the toggle; DefinitionOpen is its state.
	Definition     bool
	DefinitionOpen bool
	// DefinitionTip says what this family's document holds; empty takes
	// [TipDefinition].
	DefinitionTip string
}

// Result is what the person asked for in the header.
type Result struct {
	// Open is a click on the hand-over.
	Open bool
	// ToggleDefinition is a click on the Definition toggle.
	ToggleDefinition bool
}

// Render draws the header inline, into the row the host has open, so a
// family's own controls can stand before it.
func Render(in Input) (res Result) {
	if in.Ids == nil {
		return
	}
	scope := in.ScopeKey
	if scope == "" {
		scope = defaultScope
	}
	ids := in.Ids
	for range c.IdScope(ids.PrepareStr(scope)) {
		if in.Definition {
			tip := in.DefinitionTip
			if tip == "" {
				tip = TipDefinition
			}
			if c.Button(ids.PrepareStr("definition"), c.Atoms().Text(LabelDefinition).Keep()).
				Kind(c.ButtonKindGhost).
				Selected(in.DefinitionOpen).
				ReserveFrame().
				HoverText(tip).
				SendResp().HasPrimaryClicked() {
				res.ToggleDefinition = true
			}
		}
		if in.BaseTool != "" {
			tip := in.OpenTip
			if tip == "" {
				tip = "Open this document in " + in.BaseTool + "."
			}
			label := OpenLabel(in.BaseTool)
			if in.Opening {
				label = LabelOpening
			}
			for range c.EnabledUi(!in.Opening).KeepIter() {
				if c.Button(ids.PrepareStr("open"), c.Atoms().Text(label).Keep()).
					Kind(c.ButtonKindGhost).
					HoverText(tip).
					SendResp().HasPrimaryClicked() && !in.Opening {
					res.Open = true
				}
			}
		}
		if in.Provenance != "" {
			for range c.HoverText(TipProvenance).KeepIter() {
				weak(in.Provenance)
			}
		}
	}
	return
}

// DefinitionInput is the document of one minted window, to be read.
type DefinitionInput struct {
	// Provenance heads the view; empty draws none.
	Provenance string
	// Note is one line on how to read this family's document; empty draws
	// none.
	Note string
	// Doc is the document and how the host wants it drawn: its ids, its
	// scope key, its link and action wiring. The frontmatter follows the
	// body whatever Doc.Frontmatter says.
	Doc markdown.Input
}

// DefinitionResult is what the document's own widgets reported.
type DefinitionResult struct {
	// Markdown is the body's result: the links followed and the actions
	// taken on its fences.
	Markdown markdown.Result
}

// RenderDefinition draws the document into the current ui: the provenance,
// the note, the body, and the frontmatter last, where a reader who came
// for the prose is not held up by it.
func RenderDefinition(in DefinitionInput) (res DefinitionResult) {
	if in.Provenance != "" {
		for range c.HoverText(TipProvenance).KeepIter() {
			weak(in.Provenance)
		}
	}
	if in.Note != "" {
		weak(in.Note)
	}
	if in.Doc.Doc == nil || in.Doc.Ids == nil {
		return
	}
	in.Doc.Frontmatter = true
	res.Markdown = markdown.Render(in.Doc)
	return
}

// DrawerInput is the right-hand panel of a window that shows its
// definition beside its content.
type DrawerInput struct {
	Ids *c.WidgetIdStack
	// ScopeKey tells two drawers under one stack apart; empty takes the
	// package's.
	ScopeKey string
	// Width is the panel's opening width in points; zero takes a width a
	// fenced statement reads in without wrapping.
	Width float32
	// Body draws the definition, usually [RenderDefinition]. It runs
	// inside the panel's scroll area.
	Body func()
}

// DrawerResult is what the person asked of the drawer.
type DrawerResult struct {
	// Close is a click on the drawer's close button.
	Close bool
}

// RenderDrawer draws the panel. The host calls it only while the
// definition is open, after its top rows and before the content the panel
// stands beside: a side panel claims its room from what is left when it is
// added.
func RenderDrawer(in DrawerInput) (res DrawerResult) {
	if in.Ids == nil {
		return
	}
	scope := in.ScopeKey
	if scope == "" {
		scope = defaultScope + "-drawer"
	}
	width := in.Width
	if width <= 0 {
		width = defaultDrawerW
	}
	ids := in.Ids
	for range c.IdScope(ids.PrepareStr(scope)) {
		for range c.PanelRightInside(ids.PrepareStr("panel")).DefaultSize(width).Resizable(true).KeepIter() {
			for range c.Horizontal().KeepIter() {
				for rt := range c.RichTextLabel(LabelDefinition) {
					rt.Strong()
				}
				if c.Button(ids.PrepareStr("close"), c.Atoms().Text("×").Keep()).
					Kind(c.ButtonKindGhost).
					HoverText("Close the definition.").
					SendResp().HasPrimaryClicked() {
					res.Close = true
				}
			}
			c.Separator().Send()
			for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
				if in.Body != nil {
					in.Body()
				}
			}
		}
	}
	return
}

func weak(text string) {
	for rt := range c.RichTextLabel(text) {
		rt.Small().Weak()
	}
}
