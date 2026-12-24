package mdedit

// The proposal pane: a replacement an agent offers through propose_edit
// (mdedit_ops.go), shown for the person's verdict before anything changes.
// mdedit holds no model grant (ADR-0318): the agentic harness reads the
// document through get_document, does the model work on its own account,
// and hands the result back here.
//
// The flow is preview-then-apply, never rewrite-on-arrival: a whole-buffer
// rebind is invisible to the editor's own undo (ADR-0178 M3's standing
// caveat), so a change the reader has not looked at must not be one. The
// proposal lands in a bottom pane rendered as markdown beside the live
// preview, and Accept splices it over exactly the span it names — greyed
// when the buffer has moved since, because a splice computed against one
// buffer must not land on another. Reject and Copy are the other two answers.

import (
	"strings"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdline"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/decision"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
)

const (
	// proposalPaneFrac is the pane's share of the window height, with a
	// fallback for the frames before the window probe reports. Derived every
	// frame: egui's resizable panel keeps the size a small window squeezed it
	// to.
	proposalPaneFrac       = float32(0.42)
	proposalPaneFallbackPx = float32(300)
	proposalPaneMinPx      = float32(240)
)

const (
	tipProposalCopy = "Copy the suggested text to the clipboard. The question stays open."

	whyProposalStale = "The document changed since this was suggested, so it no longer fits. Copy it, or reject it."
)

// The options of the question, as decision.Result names them.
const (
	proposalAccept = "accept"
	proposalReject = "reject"
	proposalCopy   = "copy"
)

// The verdicts get_proposal reports for the last proposal.
const (
	outcomeApplied    = "applied"
	outcomeDiscarded  = "discarded"
	outcomeSuperseded = "superseded by a later proposal"
)

// proposal is one replacement awaiting the person's verdict.
type proposal struct {
	title   string
	content string
	// reason is why it was proposed, as the call named it
	// (app.OperationCall). Who proposed it is the trail's to say: the call
	// names a task by its id, which means nothing to a writer.
	reason string
}

// proposalState is everything the pane owns, one field on App (the
// findState shape).
type proposalState struct {
	// pending is the proposal awaiting a verdict; nil while none.
	pending *proposal

	// The span it replaces, and the buffer it was computed against — what
	// Apply splices into, and the staleness check.
	reqSrc   string
	reqStart int
	reqStop  int

	// resDoc is the parsed preview of pending.content, keyed by text (the
	// doc/docSrc shape).
	resDoc    *markdown.Doc
	resDocSrc string

	// outcome is what became of the last proposal, for get_proposal.
	outcome string
}

// proposalPaneOpen reports whether the pane renders this frame.
func (inst *App) proposalPaneOpen() (yes bool) {
	yes = inst.prop.pending != nil
	return
}

// proposalPaneHeight derives the pane's height from the measured window.
func (inst *App) proposalPaneHeight() (px float32) {
	if inst.winH <= 0 {
		return proposalPaneFallbackPx
	}
	px = inst.winH * proposalPaneFrac
	if px < proposalPaneMinPx {
		px = proposalPaneMinPx
	}
	return
}

// selectionSpan is the selection as byte offsets — in a mode where the
// editor (and so the selection) is visible — and false when there is none.
func (inst *App) selectionSpan() (start, stop int, ok bool) {
	if !inst.editorVisible() {
		return 0, 0, false
	}
	a, b := c.UnpackCursorRange(inst.cursor)
	if a == b {
		return 0, 0, false
	}
	if a > b {
		a, b = b, a
	}
	return mdline.CharToByte(inst.src, a), mdline.CharToByte(inst.src, b), true
}

// offerProposal opens the pane on a replacement of src[start:stop]. The
// caller has checked the span against the buffer. A proposal still waiting
// is superseded: the pane shows one at a time.
func (inst *App) offerProposal(p proposal, start, stop int) {
	x := &inst.prop
	if x.pending != nil {
		x.outcome = outcomeSuperseded
	}
	x.pending = &p
	x.reqSrc, x.reqStart, x.reqStop = inst.src, start, stop
	x.resDoc, x.resDocSrc = nil, ""
	inst.setStatus("suggested: " + p.title)
}

// ensureProposalDoc parses the proposal for preview, text-keyed like the main
// preview's doc/docSrc gate. Render goroutine only (markdown.Parse lowers
// through FFI).
func (inst *App) ensureProposalDoc() {
	x := &inst.prop
	if x.pending == nil {
		return
	}
	if x.resDoc != nil && x.resDocSrc == x.pending.content {
		return
	}
	x.resDoc = markdown.ParseWith([]byte(x.pending.content), inst.parseOptions())
	x.resDocSrc = x.pending.content
}

// renderProposalPane asks the question a proposal puts to the person: what is
// suggested and why, what accepting does, the answers, then the suggested
// text rendered, beside the live preview it is judged against. Callers own
// the enclosing panel.
func (inst *App) renderProposalPane() {
	x := &inst.prop
	if x.pending == nil {
		return
	}
	inst.ensureProposalDoc()
	res := decision.Render(inst.proposalQuestion())
	switch res.Chosen {
	case proposalAccept:
		inst.applyProposal()
	case proposalReject:
		inst.discardProposal()
	case proposalCopy:
		if !inst.exportInFlight() {
			// A proposal arrives through the catalog, which agents drive:
			// the model's text until the person applies it.
			inst.copyToClipboard("the suggested text", x.pending.content, agentrun.Label{Level: agentrun.LevelOwnModel}, false)
		}
	}
}

// proposalQuestion is the waiting proposal as a decision (ADR-0404 §SD3).
func (inst *App) proposalQuestion() (in decision.Input) {
	x := &inst.prop
	in = decision.Input{
		Ids: inst.ids, ScopeKey: "proposal", Origin: decision.OriginRequest, Unframed: true,
		Title:   "An agent suggests: " + x.pending.title,
		Follows: []string{"Accept " + spanDeed(x.reqSrc, x.reqStart, x.reqStop, x.pending.content) + " " + inst.proposalUndo() + " Reject leaves the document as it is."},
		Options: []decision.Option{
			{Key: proposalAccept, Label: "Accept", Icon: icons.PhCheck, Role: decision.RoleAffirm},
			{Key: proposalReject, Label: "Reject", Role: decision.RoleDecline},
			{Key: proposalCopy, Label: "Copy", Tooltip: tipProposalCopy, Role: decision.RoleOther},
		},
		Detail: func() {
			for range c.ScrollArea().Hscroll(true).Vscroll(true).AutoShrink(false, false).KeepIter() {
				// Its own scope key: the main preview renders the same
				// widget kinds in the same window.
				res := markdown.Render(markdown.Input{Ids: inst.ids, ScopeKey: "proposal-preview", Doc: x.resDoc, LinkClaims: applink.Claimed, LinkHover: inst.linkHover})
				for _, l := range res.Links {
					inst.followLink(l.URL)
				}
			}
		},
	}
	if x.pending.reason != "" {
		// Its words, not the window's.
		in.Subject = "“" + x.pending.reason + "”"
	}
	if x.pending.content == "" {
		in.Detail = nil
	}
	if inst.src != x.reqSrc {
		in.Options[0].Disabled, in.Options[0].Why = true, whyProposalStale
	}
	return
}

// proposalInField says that accepting goes through the source pane's field,
// whose undo then describes it. The field has no splice of nothing, so a
// removal goes the other way.
func (inst *App) proposalInField() bool {
	return inst.editorVisible() && inst.prop.pending.content != ""
}

func (inst *App) proposalUndo() string {
	if inst.proposalInField() {
		return "Ctrl+Z in the source takes it back."
	}
	return "Undo does not take it back."
}

// spanDeed says what putting content in place of src[start:stop] does, in the
// lines a writer counts.
func spanDeed(src string, start, stop int, content string) string {
	verb, tail := "replaces", " with the text below."
	if content == "" {
		verb, tail = "removes", "."
	}
	if start == stop {
		return "adds the text below at line " + itoa(lineOf(src, start)) + "."
	}
	if start == 0 && stop == len(src) {
		return verb + " the whole document" + tail
	}
	from, to := lineOf(src, start), lineOf(src, stop-1)
	if from == to {
		if !wholeLines(src, start, stop) {
			return verb + " part of line " + itoa(from) + tail
		}
		return verb + " line " + itoa(from) + tail
	}
	return verb + " lines " + itoa(from) + " to " + itoa(to) + tail
}

// lineOf is the line off is on, counted from 1.
func lineOf(src string, off int) int { return 1 + strings.Count(src[:off], "\n") }

// wholeLines says src[start:stop] begins and ends at line ends.
func wholeLines(src string, start, stop int) bool {
	return (start == 0 || src[start-1] == '\n') && (stop == len(src) || src[stop] == '\n' || src[stop-1] == '\n')
}

// spliceResult replaces src[start:stop] with content — Apply's one pure step.
func spliceResult(src string, start, stop int, content string) (out string) {
	out = src[:start] + content + src[stop:]
	return
}

// applyProposal splices the proposal over the span it names. The staleness
// check is the simplest sound rule: any edit since it was proposed refuses
// the apply, because a splice computed against one buffer must not land on
// another — re-anchoring a moved span is a judgment this gesture should not
// make silently.
func (inst *App) applyProposal() {
	x := &inst.prop
	if x.pending == nil {
		return
	}
	if inst.src != x.reqSrc {
		inst.fail(sourceProposal, problems.Problem{Code: codeProposalStale, Severity: problems.SeverityWarning,
			Message: "The suggestion was not put in the document, which changed since it was made. Copy it or reject it instead."})
		return
	}
	if inst.proposalInField() {
		lo := mdline.ByteToChar(inst.src, x.reqStart)
		inst.srcEdit = sourceEdit{src: inst.src, lo: lo, hi: mdline.ByteToChar(inst.src, x.reqStop),
			text: x.pending.content, caret: lo + utf8.RuneCountInString(x.pending.content)}
	} else {
		inst.rebindBuffer(spliceResult(inst.src, x.reqStart, x.reqStop, x.pending.content))
	}
	inst.setStatus("accepted: " + x.pending.title)
	inst.closeProposal(outcomeApplied)
}

// discardProposal closes the pane and drops the proposal.
func (inst *App) discardProposal() {
	inst.closeProposal(outcomeDiscarded)
}

// closeProposal drops the proposal and its request snapshot, recording what
// became of it.
func (inst *App) closeProposal(outcome string) {
	x := &inst.prop
	x.pending = nil
	x.resDoc, x.resDocSrc = nil, ""
	x.reqSrc, x.reqStart, x.reqStop = "", 0, 0
	x.outcome = outcome
}
