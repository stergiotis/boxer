package sqleditor

// A SQL editing surface for a fragment rather than a statement — the control
// ADR-0187 §SD7 puts under a panel's filter, colour block or table
// source, in place of the plain TextEdit those carry today.

import (
	"strings"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview"
)

// FieldFrame is one frame's binding for a [Field]: what it is bound to, how it
// is sized, and what the embedder wants marked.
type FieldFrame struct {
	// Value is the bound fragment. The widget writes edits back through it
	// (SendRespVal), so it must outlive the frame. A nil Value makes
	// [Field.Render] a no-op.
	Value *string
	// Hint is the empty-buffer placeholder.
	Hint string
	// Rows is the TextEdit's desired_rows. Zero means one — a fragment is a
	// line — and one selects egui's single-line form, in which Enter inserts
	// nothing and needs no disarming. Above one selects the multi-line form,
	// which wraps.
	//
	// A single-line field is kept one row whatever it is given, which costs the
	// embedder one thing worth knowing: [Field.Render] REWRITES a bound value
	// carrying newlines, folding them to spaces. A single-line control holding
	// a value it cannot show is the worse of the two surprises — see the
	// no-wrap note in Render.
	Rows uint32
	// MultiLine selects egui's multi-line form independently of Rows, so a
	// field can START at one row and grow with what it holds. Rows above one
	// implies it.
	//
	// The two are separate because they answer different questions: Rows is how
	// tall the control starts, MultiLine is whether a line break is a character
	// the user may type at all. `Rows: 1, MultiLine: true` is the on-demand
	// shape — a control that is usually a name and occasionally a formatted
	// statement.
	//
	// Nothing here bounds a multi-line field's height: it sizes to
	// max(Rows, content), so an embedder that cannot afford unbounded growth
	// must cap it, and cap it on the ui the ScrollArea is built in rather than
	// inside one (play's Map panel has both shapes, and the note there says
	// why).
	MultiLine bool
	// Width is the desired width in points; zero leaves egui's default. A
	// positive infinity is egui's fill idiom — the field takes the available
	// width of whatever it is laid out in, which is what an embedder wants when
	// the field owns its own row rather than sharing one.
	Width float32
	// Mark is a byte range within Value to underline as an error, empty when
	// there is none. The tone is the widget's ([ToneError]) rather than the
	// embedder's, for the reason the tones are exported at all: a second
	// definition would compile, look right, and drift.
	Mark nanopass.SourceRange
	// CaptureKeys is an optional keycodes bitmask captured while the field's
	// TextEdit holds focus (e.g. Enter and Escape in a single-line filter).
	CaptureKeys uint64
}

// Field is a SQL editing surface for a FRAGMENT — a predicate, a scalar
// expression, an aliased column list, a table source — as opposed to [Editor],
// which edits statements.
//
// That distinction is why it exists rather than being an [Editor] with
// `Rows: 1` (ADR-0187 §SD7). A fragment has no statement split, no
// SET prelude, no run buffer and no gutter, so nearly all of [Frame] and
// [Result] would be inapplicable rather than merely unused. What the two share
// is this package: the tones have one definition between them, and so will the
// completion catalog when it arrives.
//
// It carries no caret channel. Nothing it draws is derived from the caret, so
// one Render call is the whole contract — unlike [Editor], whose overlays are
// computed from the caret and therefore force the Bind-then-Render split. It
// is semi-retained (ADR-0267) for the lex job it memoises across frames.
//
// Render-thread-only, like every stateful widget (ADR-0013).
type Field struct {
	// ids and scopeKey are the host's id stack and this field's scope in it.
	ids      *c.WidgetIdStack
	scopeKey string

	// Lex-tier colour job, keyed by the fragment it describes.
	job    typed.RetainedFffiHolderTyped[c.CodeViewJobS]
	jobFor string
	jobOk  bool
}

// NewField returns a field scoped under scopeKey on the host's ids; empty
// scopeKey uses "sqlfield". Two fields under one stack need distinct keys. A
// field without ids draws nothing.
func NewField(ids *c.WidgetIdStack, scopeKey string) (inst *Field) {
	if scopeKey == "" {
		scopeKey = "sqlfield"
	}
	return &Field{ids: ids, scopeKey: scopeKey}
}

// FieldResult is what one [Field.Render] reports.
type FieldResult struct {
	// Changed is true on the frame the bound fragment was edited.
	Changed bool
	// Id is the underlying TextEdit's widget id, for focus requests and
	// captured-key queries.
	Id uint64
	// Flags is the underlying TextEdit's response flags for this frame.
	Flags c.ResponseFlagsE
}

// Render draws the field. A nil [FieldFrame.Value] makes it a no-op.
func (inst *Field) Render(f FieldFrame) (res FieldResult) {
	if f.Value == nil || inst.ids == nil {
		return
	}
	for range c.IdScope(inst.ids.PrepareStr(inst.scopeKey)) {
		res = inst.render(f)
	}
	return
}

// render is Render's body, inside the field's scope.
func (inst *Field) render(f FieldFrame) (res FieldResult) {
	ids := inst.ids
	view := *f.Value
	rows := f.Rows
	if rows == 0 {
		rows = 1
	}
	// A SINGLE-LINE field is a line, and is held to one however the text
	// arrived. Two things can otherwise make it taller, and neither is egui
	// misbehaving:
	//
	//   - The layouter installed with the highlight job wraps at the widget's
	//     width. egui's own singleline rule (lay out at infinite width, scroll
	//     horizontally) lives in the DEFAULT layouter and does not reach a
	//     custom one, so a highlighted single-line field wraps where a plain
	//     TextEdit would not. NoWrapLayout below restores it.
	//   - A singleline TextEdit refuses Enter, but a PASTE carries newlines
	//     straight into the buffer, and the galley then has real logical lines
	//     to lay out. Folding them to spaces is what keeps the row count at
	//     one; the alternative is a control silently several rows tall.
	//
	// Measured before this: play's Map panel took a multi-line table source
	// into a 240pt-wide one-row field and drew it SEVEN rows tall, which ate
	// the map underneath it.
	// Rows above one has always meant the multi-line form; MultiLine says so
	// without also making the control start tall.
	multiline := f.MultiLine || rows > 1
	if !multiline {
		if folded := foldNewlines(view); folded != view {
			view = folded
			*f.Value = folded
		}
	}
	// CodeEditor is egui's `code_editor()` preset, which sets monospace AND
	// tab-capture. The font is wanted; the tab-capture is not, and it is
	// released rather than inherited: a field is a CONTROL in a strip, not a
	// document, so Tab has to reach the control beside it. [Editor] keeps the
	// capture because there an indent is part of the text being written.
	b := c.TextEdit(ids.PrepareStr("text"), view, multiline).
		CodeEditor().
		LockFocus(false).
		DesiredRows(rows).
		HintText(f.Hint)
	if f.CaptureKeys != 0 {
		b = b.CaptureKeys(f.CaptureKeys)
	}
	if !multiline {
		b = b.NoWrapLayout()
	}
	if f.Width > 0 {
		b = b.DesiredWidth(f.Width)
	}
	// The overlays ride the highlight job's layouter, so they reach the buffer
	// only when one installed — the same ordering [Editor] keeps, and the only
	// case where their spans have been reconciled against a live edit.
	if job, ok := inst.highlightJob(view); ok {
		b = b.HighlightJob(job)
		if styled, styledOk := codeview.BuildStyledSections(markSections(len(view), f.Mark)); styledOk {
			b = b.SectionStyled(styled)
		}
	}
	res.Id = b.Id()
	res.Flags = b.SendRespVal(f.Value)
	res.Changed = res.Flags.HasChanged()
	return
}

// newlineFolder turns every line break into a single space. A replacer rather
// than a strings.Map so CRLF collapses to ONE space instead of two.
var newlineFolder = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// foldNewlines is newlineFolder with the common case — no line break at all —
// costing a scan and no allocation.
func foldNewlines(s string) string {
	if !strings.ContainsAny(s, "\n\r") {
		return s
	}
	return newlineFolder.Replace(s)
}

// highlightJob returns the retained CodeViewJob for the fragment, rebuilding
// the lex tier only when it changed since the last frame (idle frames re-splice
// the retained holder for free).
//
// There is no semantic tier here, and it is not an omission: [Editor]'s L2 runs
// highlight.Highlight, which needs a parse, and a fragment is not a statement —
// the lex tier is the only one that answers on one at all. An empty fragment
// renders plain, since the hint text has no bytes to colour.
func (inst *Field) highlightJob(src string) (job typed.RetainedFffiHolderTyped[c.CodeViewJobS], ok bool) {
	if src == "" {
		return job, false
	}
	if !inst.jobOk || inst.jobFor != src {
		inst.job = codeview.BuildSqlLex(src)
		inst.jobFor = src
		inst.jobOk = true
	}
	return inst.job, true
}

// markSections turns an error range into the field's one overlay, clamped to
// the fragment it describes.
//
// The clamp is load-bearing rather than defensive. The range is the embedder's,
// derived from a parse of a buffer that can be one frame behind the one being
// drawn — the FFI carries an edit back at end of frame — so a fragment the user
// has just shortened routinely arrives with a range past its end. Rust-side
// normalization drops an inverted section, but an out-of-range one would
// describe bytes that are not there.
func markSections(srcLen int, mark nanopass.SourceRange) (out []codeview.StyledSection) {
	if mark.Empty() {
		return
	}
	start, stop := max(mark.Start, 0), min(mark.End, srcLen)
	if stop <= start {
		return
	}
	return []codeview.StyledSection{{
		Start: uint32(start),
		Stop:  uint32(stop),
		Flags: codeview.StyleUnderline,
		Color: ToneError,
	}}
}
