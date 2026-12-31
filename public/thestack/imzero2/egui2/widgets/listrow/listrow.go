// Package listrow draws one row of a navigation list in a side pane: a label
// that opens, shows or jumps to what it names. It is a fluid widget
// (ADR-0267): the caller draws the rows in its own loop, supplies the ids and
// the marks, and reads the click from the response.
//
//	for range listrow.Rows() {
//	    for _, v := range views {
//	        r := listrow.New(ids.PrepareStr(v.Key), v.Title, open[v.Key]).State(v.Needs).Tip(v.About)
//	        if r.SendResp().HasPrimaryClicked() {
//	            show(v.Key)
//	        }
//	    }
//	}
//
// A mark says that what the row stands for is shown. The row does not choose:
// several rows or none can be marked, and content can stand between them. A
// setting that takes exactly one of a few values is a selector; a hierarchy
// that folds is a tree; rows with columns, or more of them than a person
// scrolls through, are a recordtable. The caption above a group of rows is a
// sectionhead.
//
// A row whose detail opens in the list, under the row, says so with a caret:
//
//	open := shown == r.Id
//	if listrow.New(ids.PrepareStr(r.Id), r.Title, open).Open(open).SendResp().HasPrimaryClicked() {
//	    …
//	}
//
// The row is as wide as the pane, and the whole of it, a second line too, is
// highlighted and takes the click. It has the same height at rest, hovered and
// marked, and paints nothing outside itself; a button for the thing goes on a
// line of its own under the row, or in the detail the row opens. When the pane is too
// narrow the state is cut first and then the label, except that a state with a
// tone stays longer than the text at the right. What is cut is in the tooltip,
// which opens beside the row where the window has room for it there. Only the
// client knows what is cut, so the host reads nothing back about it.
//
// The rows are reached with the Tab and arrow keys and pressed with Enter or
// Space, as buttons are; the widget adds no keys of its own.
package listrow

import (
	"iter"

	"github.com/stergiotis/boxer/public/functional"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// Fluid is one row, built by New and drawn by SendResp.
type Fluid struct {
	id        c.WidgetIdCreatorI
	label     string
	marked    bool
	icon      string
	state     string
	stateTone styletokens.Tone
	right     string
	below     string
	caret     bool
	open      bool
	indent    int
	tip       string
	name      string
}

// New starts the row label; marked when what it stands for is shown. The id
// has to follow the thing and not its place in the list, or the keyboard
// focus moves to another row when the list changes.
func New(id c.WidgetIdCreatorI, label string, marked bool) Fluid {
	return Fluid{id: id, label: label, marked: marked}
}

// Icon puts a glyph before the label.
func (inst Fluid) Icon(glyph string) Fluid { inst.icon = glyph; return inst }

// State puts a few words after the label, small and weak: what the thing
// needs, how it stands. They are the first to be cut, unless they have a tone.
func (inst Fluid) State(text string) Fluid { inst.state = text; return inst }

// StateTone colours the state in a tone's text colour, for a warning or an
// error, and lets it outrank the text at the right in a narrow pane. The
// words have to say it too. ToneNeutral, the default, is weak.
func (inst Fluid) StateTone(tone styletokens.Tone) Fluid { inst.stateTone = tone; return inst }

// Right puts small text at the row's right edge: a count, a time. It has the
// room the label leaves, and half the row in any case.
func (inst Fluid) Right(text string) Fluid { inst.right = text; return inst }

// Below puts a second line under the label, small and weak: where the thing
// is, the words a search found. It is one line, cut at the row's right edge.
// The rows of a list all have one or none has, so that they are equally high.
func (inst Fluid) Below(text string) Fluid { inst.below = text; return inst }

// Open says that a click opens the row's detail under it, and whether it is
// open. The row then starts with a caret. It is apart from the mark, which
// such a row usually has while it is open. A row that shows something
// elsewhere, in a pane or a window, has no caret.
func (inst Fluid) Open(open bool) Fluid { inst.caret, inst.open = true, open; return inst }

// Indent moves the row's texts in by level steps, for a list that shows a
// hierarchy without folding it. The highlight and the click area keep the
// full width.
func (inst Fluid) Indent(level int) Fluid { inst.indent = level; return inst }

// Tip is the tooltip. The row's own texts are put before it while one of them
// is cut, so it need not repeat them.
func (inst Fluid) Tip(text string) Fluid { inst.tip = text; return inst }

// AccessibleName replaces the name of the row in the accessibility tree,
// which is the label, the state, the right text and the second line, with
// commas between and without the icons in them.
func (inst Fluid) AccessibleName(name string) Fluid { inst.name = name; return inst }

// SendResp draws the row in the current ui and returns the response of the
// last frame; HasPrimaryClicked is the click.
func (inst Fluid) SendResp() c.ResponseFlagsE {
	b := c.ListRow(inst.id, inst.label, inst.marked, styletokens.PaddingHair(styletokens.ActiveDensity()))
	if inst.icon != "" {
		b = b.Icon(inst.icon)
	}
	if inst.state != "" {
		b = b.State(inst.state, uint8(inst.stateTone))
	}
	if inst.right != "" {
		b = b.Right(inst.right)
	}
	if inst.below != "" {
		b = b.Below(inst.below)
	}
	if inst.caret {
		b = b.Open(inst.open)
	}
	if inst.indent > 0 {
		b = b.Indent(uint32(inst.indent))
	}
	if inst.tip != "" {
		b = b.Tip(inst.tip)
	}
	if inst.name != "" {
		b = b.AccessibleName(inst.name)
	}
	return b.SendResp()
}

// Rows stacks what the loop's body draws at the spacing of a list's rows. A
// caption or other content that wants the pane's spacing stands between two
// such loops, and a list whose rows open in place is drawn without them.
func Rows() iter.Seq[functional.NilIteratorValueType] {
	return func(yield func(functional.NilIteratorValueType) bool) {
		for v := range c.Vertical().KeepIter() {
			d := styletokens.ActiveDensity()
			c.UiSetItemSpacing(styletokens.GapItems(d), styletokens.PaddingHair(d))
			if !yield(v) {
				return
			}
		}
	}
}
