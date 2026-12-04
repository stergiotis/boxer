package play

// play_definition.go carries the two surfaces an embedded instance derives
// from the document it was defined by: the **Definition drawer** (the whole
// document, on demand) and the **preamble** (a short explanatory passage the
// author chose to keep over the numbers, always visible). It also carries the
// **dataset notice**, which rides in the same strip but comes from the host
// rather than the document — see [PlayApp.SetDatasetNotice].
//
// The Definition drawer is the markdown document an embedded instance was
// defined BY, rendered as a right-hand drawer the top bar's "Definition"
// toggle opens.
//
// It replaces the ADR-0132 §SD3 "Copy SQL" button, which exported the buffer
// and only the buffer. A sqlapplet's document carries more than that — the
// frontmatter that decides which panels open, the prose that says what the
// numbers mean, and the SQL — and it is the artifact the applet was minted
// from, so showing it is both the fuller export and the more honest one. The
// clipboard escape hatch survives inside it, per fenced block.
//
// Ordinary playgrounds have no definition: the buffer is the user's own and
// stands behind nothing. The drawer and its toggle are absent there.

import (
	"bytes"
	"context"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/docheader"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
)

// definitionDrawerWidth is the drawer's opening width in points: wide enough
// for a fenced SELECT to read without wrapping, narrow enough to leave the
// result panes the larger half of a 900pt applet window (the adhocdemo
// archetype — the narrowest window an applet realistically opens in). The
// panel is resizable from there, and the dock beside it reflows.
const definitionDrawerWidth float32 = 380

// definitionView is the parsed definition document plus the drawer's open
// state. The document is parsed once, at SetDefinitionMarkdown, and rendered
// many times — the retain-once/render-many shape markdown.Doc documents.
type definitionView struct {
	doc  *markdown.Doc
	open bool
}

// SetDefinitionMarkdown hands play the document this instance was defined by:
// a sqlapplet's markdown source (ADR-0132 §SD1) — frontmatter as the manifest,
// prose as the explanation, the first `sql` fence as this buffer. It turns on
// the top bar's "Definition" toggle and the drawer behind it. Call it between
// construction and mount, like the tab registry; empty source leaves the
// affordance off, which is what an ordinary playground wants.
//
// Parsing happens here rather than per frame. Images resolve through no vault
// — the seam carries the document's bytes and not the book's FS, so a doc that
// embeds one degrades to markdown's glyph-hyperlink fallback.
func (inst *PlayApp) SetDefinitionMarkdown(src []byte) {
	if len(bytes.TrimSpace(src)) == 0 {
		inst.definition = nil
		return
	}
	inst.definition = &definitionView{doc: markdown.Parse(src)}
}

// SetDefinitionProvenance says where the document of
// [PlayApp.SetDefinitionMarkdown] came from, as the header and the drawer
// word it: the book and the path of a committed document, "stored" for one
// a store keeps (ADR-0415 §SD6). Empty draws none, which is right for a
// document that came from neither.
func (inst *PlayApp) SetDefinitionProvenance(label string) { inst.definitionProvenance = label }

// renderDefinitionPanel draws the drawer when it is open. Render calls it
// between the status bar and the central panel: egui lays side panels out in
// the order they are added, so one added after the central panel would be
// squeezed against an already-claimed remainder.
func (inst *PlayApp) renderDefinitionPanel() {
	d := inst.definition
	if d == nil || !d.open {
		return
	}
	// Its own scope keys isolate the document's derived widget ids
	// (markdown.Doc.Render's documented invariant) so the drawer cannot
	// collide with a Docs or Snippets pane rendering another document the
	// same frame. The frontmatter IS the manifest half of the definition —
	// title, icon, endpoint, the pinned `tabs:` list — and the drawer
	// draws it last, so the prose the author wrote opens it.
	if docheader.RenderDrawer(docheader.DrawerInput{Ids: inst.ids, ScopeKey: "definitionDrawer", Width: definitionDrawerWidth,
		Body: func() { inst.renderDefinitionDoc(d.doc) }}).Close {
		d.open = false
	}
}

// SetPreambleMarkdown hands play the explanatory passage an applet author
// wants standing over the results — a sqlapplet's `md preamble` aux fence.
// It renders above every result pane, inside the central panel, so it reads
// as a header on the data rather than as another piece of toolbar. Call it
// between construction and mount; empty source renders nothing.
//
// Separate from [PlayApp.SetDefinitionMarkdown] on purpose: the definition is
// the whole document a reader opens deliberately, the preamble is the couple
// of sentences they should not have to open anything to see. An applet may
// have either, both, or neither.
func (inst *PlayApp) SetPreambleMarkdown(src []byte) {
	if len(bytes.TrimSpace(src)) == 0 {
		inst.preamble = nil
		return
	}
	inst.preamble = markdown.Parse(src)
}

// SetDatasetNotice hands play a runtime notice about this instance's data
// preconditions — in practice, that a declared ad-hoc dataset alias has no
// dataset behind it yet (ADR-0134 §SD4). It renders above the preamble,
// inside the central panel, so the reader meets the reason the panes are
// empty before the prose explaining what the panes would mean.
//
// Unlike [PlayApp.SetPreambleMarkdown] this is expected to be re-set while
// the instance is live, as the condition it reports appears and clears;
// empty source clears it. It reparses on every call, so a caller that
// re-derives the same text each frame should compare before setting.
//
// It is the host's surface, not the document's: play has no idea what
// produces a given alias, and the embedder that declared the alias does.
func (inst *PlayApp) SetDatasetNotice(src []byte) {
	if len(bytes.TrimSpace(src)) == 0 {
		inst.datasetNotice = nil
		return
	}
	inst.datasetNotice = markdown.Parse(src)
}

// renderDatasetNotice draws the notice strip, immediately above the preamble
// and under the same panel discipline: non-resizable, sized to its content.
func (inst *PlayApp) renderDatasetNotice() {
	if inst.datasetNotice == nil {
		return
	}
	ids := inst.ids
	for range c.PanelTopInside(ids.PrepareStr("datasetNoticePanel")).Resizable(false).KeepIter() {
		// Its own scope key, for the reason the preamble has one: more than
		// one markdown doc renders per frame.
		inst.followLinks(markdown.Render(markdown.Input{Ids: ids, ScopeKey: "datasetNoticeBody", Doc: inst.datasetNotice, LinkClaims: inst.linkClaims(), LinkHover: inst.linkHover(dataAuthor)}), dataAuthor)
		c.Separator().Send()
	}
}

// renderPreamble draws the preamble strip. Render calls it inside the central
// panel, above the DockArea, so it spans every result tab and leaves the top
// bar to the controls. Non-resizable, so it fits its content the way the top
// bar fits its buttons — a two-line preamble reserves two lines. A runaway
// one squeezes the panes, which is the author's signal to move the prose into
// the document proper, where the Definition drawer already shows it.
func (inst *PlayApp) renderPreamble() {
	if inst.preamble == nil {
		return
	}
	ids := inst.ids
	for range c.PanelTopInside(ids.PrepareStr("preamblePanel")).Resizable(false).KeepIter() {
		// Its own scope key — the same invariant the Definition drawer
		// observes, and it matters more here: both documents can be on
		// screen in the same frame.
		inst.followLinks(markdown.Render(markdown.Input{Ids: ids, ScopeKey: "preambleBody", Doc: inst.preamble, LinkClaims: inst.linkClaims(), LinkHover: inst.linkHover(dataAuthor)}), dataAuthor)
		c.Separator().Send()
	}
}

// renderDefinitionDoc emits the document body. With a bus wired, every SQL
// fence carries a Copy button — the ADR-0132 §SD3 clipboard escape hatch,
// attached now to the block it copies rather than to a toolbar button that
// could only ever mean the whole buffer. Without a bus the clipboard is
// unreachable, so the buttons are withheld rather than rendered dead (the
// sqlBlockActionable stance: an affordance that does nothing is worse than
// no affordance).
func (inst *PlayApp) renderDefinitionDoc(doc *markdown.Doc) {
	in := markdown.Input{Ids: inst.ids, ScopeKey: "definition-doc", Doc: doc, LinkClaims: inst.linkClaims(), LinkHover: inst.linkHover(dataAuthor)}
	if inst.bus != nil {
		in.ActionLabels = []string{"Copy"}
		in.CodeActionFilter = sqlBlockActionable
	}
	res := docheader.RenderDefinition(docheader.DefinitionInput{Provenance: inst.definitionProvenance, Doc: in}).Markdown
	inst.followLinks(res, dataAuthor)
	for _, act := range res.Actions {
		inst.copyToClipboard("the fence", act.Text)
	}
}

// copyToClipboard hands text to the clipboard broker as a labelled payload
// (ADR-0317 §SD1); what names the text on the status line, where the
// broker's record lands after its reply — by reference as a handle, as
// plaintext, or refused with the reason (W8). The label is the person's:
// the buffer, a row's id and a projection's rule are the window's own text.
// It runs off the frame goroutine, counted into the window's lifetime,
// because Write blocks until the broker acks, and it is a Request rather
// than a Publish because only the request leg is audited.
//
// Silent without a bus: callers check CanCopy and withhold the affordance
// rather than render a dead one.
func (inst *PlayApp) copyToClipboard(what string, text string) {
	bus := inst.bus
	if bus == nil {
		return
	}
	inst.client.Go(func(context.Context) {
		rec, err := clipboardbroker.Write(inst.ioCtx, bus, clipboardbroker.Payload{Text: text, Source: string(AppId) + ":" + what})
		if err != nil {
			inst.reportProblem(problemSourceCopy, problems.Problem{Code: "copy_failed", Cause: err,
				Message: "Nothing was copied: the clipboard did not take " + what + "."})
			return
		}
		note := "copied " + what
		if rec.Handle != "" {
			note += " by reference (" + rec.Handle + "): paste it inside boxer"
		}
		inst.setActionNote(note)
	})
}

// setActionNote lands an action's outcome for the status line; empty
// clears it. Written after the reply, off the frame goroutine.
func (inst *PlayApp) setActionNote(note string) {
	inst.actionMu.Lock()
	inst.actionNote = note
	inst.actionNoteAt = time.Now()
	inst.actionMu.Unlock()
}

// actionNoteNow is the last action's outcome, "" when none stands.
func (inst *PlayApp) actionNoteNow() (note string) {
	note, _ = inst.actionNoteWithTime()
	return
}

// actionNoteWithTime is the last action's outcome and when it was set.
func (inst *PlayApp) actionNoteWithTime() (note string, at time.Time) {
	inst.actionMu.Lock()
	note, at = inst.actionNote, inst.actionNoteAt
	inst.actionMu.Unlock()
	return
}

// CanCopy reports whether the clipboard is reachable from this instance —
// what an affordance that only exists to copy is gated on.
func (inst *PlayApp) CanCopy() bool { return inst.bus != nil }
