package mdedit

import (
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdline"
	"unicode"

	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdownhighlight"
)

// The formatting bar wraps the selection in markup.
//
// It rides `insertAtCursor` (ADR-0063), whose contract makes wrapping possible
// at all: the splice REPLACES the current selection and leaves the caret just
// past what it inserted. So Go reads the selected text out of its own copy of
// the buffer, wraps it, and hands the whole thing over as the replacement —
// the text stays authoritative in the TextEdit throughout, and undo, focus and
// the caret are all still egui's (ADR-0178 §Decision 1).
//
// Both halves read the caret from the SAME frame: Go's copy arrives on the
// ReportCursor databinding and Rust splices at its persisted TextEditState,
// and neither is this frame's live value. They agree with each other, which is
// what matters — a click on a toolbar button does not move the caret.
//
// Deliberately absent: heading, list and blockquote. Those prefix a LINE, and
// `insertAtCursor` inserts at the caret, so they would only be correct with
// the caret already at the line start. Doing them properly means rewriting the
// buffer Go-side, which contradicts §Decision 1 and costs the widget's undo
// history — a worse trade than typing `## ` by hand. They wait for a
// line-aware seam.

// formatAction is one button on the bar: its id-stack key, which is also
// its name in [mdline.Wraps], the label it shows and the tip at the widget.
type formatAction struct {
	key   string
	label string
	tip   string
}

// formatActions is the bar, in the order it renders.
var formatActions = []formatAction{
	{key: "bold", label: "B", tip: "Bold — wraps the selection in ** **, or inserts a placeholder."},
	{key: "italic", label: "I", tip: "Italic — wraps the selection in * *, or inserts a placeholder."},
	{key: "code", label: "`", tip: "Inline code — wraps the selection in backticks."},
	{key: "strike", label: "S", tip: "Strikethrough — wraps the selection in ~~ ~~."},
	{key: "mark", label: "H", tip: "Highlight — wraps the selection in == ==, the Obsidian highlight."},
	{key: "link", label: "Link", tip: "Link — wraps the selection as a link label and leaves `url` to fill in."},
}

// formatSnippet is the replacement text for one action against a selection
// given as CHAR offsets, the unit the caret report carries: the selection
// wrapped, or the placeholder when the caret is collapsed — the button
// always produces a word to type over.
func formatSnippet(src string, act formatAction, selStart, selEnd int) (snippet string) {
	return mdline.WrapSnippet(src, mdline.Wraps[act.key], selStart, selEnd)
}

// renderFormatBar draws the formatting buttons and returns the snippet a click
// produced, or "" when nothing was clicked.
//
// The snippet is returned rather than applied because it has to reach the
// TextEdit as a builder method on the widget itself, which renders later in
// the frame — the same shape play's snippet library uses.
func (inst *App) renderFormatBar() (snippet string) {
	selStart, selEnd := c.UnpackCursorRange(inst.cursor)
	for _, act := range formatActions {
		clicked := false
		for range c.HoverText(act.tip).KeepIter() {
			clicked = c.Button(inst.ids.PrepareStr("fmt-"+act.key), formatAtoms[act.key]).
				SendResp().HasPrimaryClicked()
		}
		if clicked && snippet == "" {
			snippet = formatSnippet(inst.src, act, selStart, selEnd)
		}
	}
	return
}

// formatAtoms holds each button's label, built once — identical retained bytes
// intern to one blob rather than being rebuilt every frame.
var formatAtoms = func() map[string]typed.RetainedFffiHolderTyped[c.AtomsS] {
	out := make(map[string]typed.RetainedFffiHolderTyped[c.AtomsS], len(formatActions))
	for _, act := range formatActions {
		out[act.key] = c.Atoms().Text(act.label).Keep()
	}
	return out
}()

// ---------------------------------------------------------------------------
// Readout
// ---------------------------------------------------------------------------

// wordsPerMinute is the reading pace the estimate divides by. 200 is the
// conventional figure for silent prose reading; it is a round number standing
// in for a distribution, not a measurement of anybody.
const wordsPerMinute = 200

// docStats is the readout under the bar.
type docStats struct {
	Words int
	Chars int
	// ReadMinutes is the reading estimate, rounded UP to a whole minute so a
	// short document reads "1 min" rather than "0 min".
	ReadMinutes int
}

// countStats derives the readout from the lex spans rather than from the raw
// buffer, which is the difference between counting a document and counting its
// markup. Delimiters, list bullets, table pipes, URLs, frontmatter and fenced
// code bodies are all excluded; inline code is kept, because a reader reads it.
//
// Chars counts the characters of the same prose, for the same reason. A word
// is a run of prose without white space, and inline markup does not end one:
// "un**believ**able," is one word, as it is on the page.
func countStats(src string, spans []markdownhighlight.Span) (st docStats) {
	inWord := false
	end := int32(0)
	for _, s := range spans {
		if s.Start != end {
			inWord = false
		}
		end = s.Stop
		switch {
		case proseCategories[s.Category]:
		case inlineMarkup[s.Category]:
			continue
		default:
			inWord = false
			continue
		}
		for _, r := range src[s.Start:s.Stop] {
			st.Chars++
			switch {
			case unicode.IsSpace(r):
				inWord = false
			case !inWord:
				inWord = true
				st.Words++
			}
		}
	}
	if st.Words > 0 {
		st.ReadMinutes = (st.Words + wordsPerMinute - 1) / wordsPerMinute
	}
	return
}

// inlineMarkup is the markup that sits inside a line of prose and shows
// nothing of its own, so the text on its two sides reads as one.
var inlineMarkup = map[markdownhighlight.CategoryE]bool{
	markdownhighlight.CategoryStrongDelim:     true,
	markdownhighlight.CategoryEmphasisDelim:   true,
	markdownhighlight.CategoryStrikeDelim:     true,
	markdownhighlight.CategoryHighlightDelim:  true,
	markdownhighlight.CategoryInlineCodeDelim: true,
	markdownhighlight.CategoryLinkPunct:       true,
	markdownhighlight.CategoryLinkUrl:         true,
	markdownhighlight.CategoryWikilinkPunct:   true,
	markdownhighlight.CategoryTagMarker:       true,
}

// proseCategories is what counts as something a person reads.
//
// Inline code is in: it sits mid-sentence and is read with the sentence. A
// fenced block's body is out, along with every delimiter, marker, URL, table
// rule and frontmatter field — none of which the reader reads as prose, and
// all of which would inflate the estimate for a technical document most of all.
var proseCategories = map[markdownhighlight.CategoryE]bool{
	markdownhighlight.CategoryPlain:           true,
	markdownhighlight.CategoryHeadingText:     true,
	markdownhighlight.CategoryStrongText:      true,
	markdownhighlight.CategoryEmphasisText:    true,
	markdownhighlight.CategoryStrikeText:      true,
	markdownhighlight.CategoryHighlightText:   true,
	markdownhighlight.CategoryInlineCodeText:  true,
	markdownhighlight.CategoryLinkLabel:       true,
	markdownhighlight.CategoryWikilinkTarget:  true,
	markdownhighlight.CategoryTableHeaderText: true,
	markdownhighlight.CategoryTableCellText:   true,
	markdownhighlight.CategoryCalloutType:     true,
	// A tag's body counts, its `#` does not — the same split the heading
	// marker and its text get. `#project/frontend` is a word the writer chose
	// and reads as one; the marker is punctuation that files it.
	markdownhighlight.CategoryTagText: true,
}
