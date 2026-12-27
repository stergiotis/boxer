package notebook

import (
	"strconv"
	"strings"

	chatlaunch "github.com/stergiotis/boxer/apps/chat/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/bgjobrow"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/docdoors"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/editexternally"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// The row over the notebook, and the window with none open.

const (
	labelRun     = "Run"
	labelRunMore = "Run again"
	labelRunning = "Running…"
	labelKeepAll = "Keep all"

	tipRun     = "Compute every query on the server. Nothing is stored."
	tipRunSome = "Compute the queries that have no current result, each with the ones it is computed together with. The others keep their results. Nothing is stored."
	tipRunMore = "Every query has a current result. Compute all of them again."
	tipNextOne = "Go to the next cell an agent changed. Keep or Revert, beside the cell, settles it."
	tipKeepAll = "Leave every change as the agent wrote it. The list of changes still has them."
)

// renderStatus draws the row over the notebook: the command the window is
// for, where the notebook stands, what an agent changed and what is wrong. A
// run draws its progress in it, so that nothing below moves.
func (inst *App) renderStatus() {
	snap := inst.problems.Snapshot()
	// Aligned by the top: a chip, which lays itself out, would hang below the
	// centre line of a row of buttons.
	for range c.HorizontalTop().KeepIter() {
		if inst.nb != nil {
			inst.renderRun()
		}
		inst.renderPhase()
		for range c.HorizontalWrapped().KeepIter() {
			c.UiSetMinHeight(statusRowHeight)
			inst.renderStanding(snap)
		}
	}
}

// statusRowHeight is a framed button's height, on whose centre line the words
// of the row stand.
const statusRowHeight = 26

// renderStanding is the rest of the row: the notebook's name or its run, an
// agent's changes and what is wrong.
func (inst *App) renderStanding(snap problems.Snapshot) {
	if job := &inst.cells.job; job.Running() {
		bgjobrow.Render(bgjobrow.Input{Job: job, Ids: inst.ids, ScopeKey: "runJob", Cancel: true, Inline: true, RateUnit: "queries"})
	} else if inst.doc != nil {
		for range c.HoverText(inst.doc.origin).KeepIter() {
			c.Label(inst.doc.name).Send()
		}
		if detail := inst.phaseDetail(); detail != "" {
			weakLabel(detail)
		}
	}
	if inst.doc != nil && inst.bus != nil && (inst.externalEdit.Active() || inst.externalEdit.Conflict()) {
		if r := editexternally.Render(editexternally.Input{
			Ids: inst.ids, ScopeKey: "editExternallyStatus", Editing: &inst.externalEdit, Bus: inst.bus, BusCtx: inst.scope.TailContext(),
			Name: inst.doc.name, Text: string(inst.doc.text), Disabled: inst.collect.job.Running(), Small: true,
		}); r.Replace {
			inst.applyExternalSave(r.Text)
		}
	}
	inst.renderSuggestedCount()
	inst.renderMarkCount()
	if !snap.Empty() || inst.note != "" {
		if r := problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "notebook-problems", Problems: snap, State: &inst.chip,
			Note: inst.note, NoteAt: inst.noteAt}); r.Dismiss != 0 {
			inst.problems.Dismiss(r.Dismiss)
		}
	}
}

// renderRun draws the one primary command: it runs what has no current
// result, and says how many queries that is where it is not all of them.
func (inst *App) renderRun() {
	needed, all := len(inst.cells.needed), len(queriesOf(inst.nb))-len(inst.cells.blocked)
	label, tip, kind := labelRun, tipRun, c.ButtonKindPrimary
	switch {
	case inst.cells.runBusy():
		label = labelRunning
	case needed == 0 && all > 0:
		label, tip, kind = labelRunMore, tipRunMore, c.ButtonKindSecondary
	case needed < all:
		label, tip = labelRun+" "+strconv.Itoa(needed), tipRunSome
	}
	why := inst.cells.whyNoRun()
	if len(queriesOf(inst.nb)) == 0 && inst.cells.openKey() != 0 {
		// The query being written is the first one: Run takes it in.
		why = ""
	}
	if why != "" {
		tip = why
	}
	button := func() bool {
		return c.Button(inst.ids.PrepareStr("run"), c.Atoms().Text(icons.PhPlay+" "+label).Keep()).Kind(kind).Extend().HoverText(tip).
			SendResp().HasPrimaryClicked()
	}
	if why != "" {
		for range c.EnabledUi(false).KeepIter() {
			button()
		}
	} else if button() {
		if err := inst.settleTyping(); err != nil {
			inst.setNote("Nothing was run: " + errorBrief(err) + ".")
			return
		}
		inst.runGesture()
	}
}

// phaseDetail says what the phase leaves open, in a few words.
func (inst *App) phaseDetail() string {
	switch inst.observePhase() {
	case phaseNeedsRun:
		needed, blocked, all := len(inst.cells.needed), len(inst.cells.blocked), len(queriesOf(inst.nb))
		without := countOf(all, "query", "queries") + " without a current result"
		if needed+blocked < all {
			without = strconv.Itoa(needed+blocked) + " of " + without
		}
		if blocked > 0 {
			without += ", " + strconv.Itoa(blocked) + " cannot run"
		}
		return without
	case phaseStored:
		if inst.doc.ref != nil {
			return "stored " + clock(inst.doc.ref.snap)
		}
	}
	return ""
}

// renderMarkCount says how many changes of an agent's wait for the person,
// and leads from one to the next. The window never scrolls there by itself.
func (inst *App) renderMarkCount() {
	n := len(inst.cells.marks)
	if n == 0 {
		return
	}
	if c.Button(inst.ids.PrepareStr("nextMark"), c.Atoms().Text(countOf(n, "change", "changes")+" by an agent "+icons.PhCaretRight).Keep()).
		Kind(c.ButtonKindTertiary).Extend().HoverText(tipNextOne).SendResp().HasPrimaryClicked() {
		inst.views.show(viewNotebook)
		inst.cells.nextMark()
	}
	if c.Button(inst.ids.PrepareStr("keepAll"), c.Atoms().Text(labelKeepAll).Keep()).Kind(c.ButtonKindGhost).Extend().
		HoverText(tipKeepAll).SendResp().HasPrimaryClicked() {
		inst.cells.keepAll()
	}
}

// firstTab is the one pane of an empty window.
const firstTab uint64 = 1

const (
	titleFirst      = "What do you want to find out?"
	textFirst       = "Write a query, run it, and say in your own words what it shows. Text and results stay together in one notebook."
	labelFirstQuery = "Start with a query"
	tipFirstQuery   = "Begin a notebook with a query to write."
	labelAskChat    = "Ask a chat…"
	tipAskFirst     = "Open a chat with a question begun for you: say what the notebook should find out. The chat writes into this window, and you see and settle each change."
	tipAskAbout     = "Open a chat with a question about this notebook begun for you. Nothing is sent before you press Send there."
)

// renderFirst is the window with nothing open: where the work begins, and the
// ways to a notebook that exists. The Notebook menu lists them all.
func (inst *App) renderFirst(ctx app.FrameContextI) {
	c.AddSpace(emptyPageTop)
	for rt := range c.RichTextLabel(titleFirst) {
		rt.Heading().Strong()
	}
	c.Label(textFirst).Wrap().Send()
	c.AddSpace(emptyPageGap)
	why := inst.fileWhy()
	busy := inst.doorBusy() == doorOpening
	for range c.HorizontalWrapped().KeepIter() {
		if c.Button(inst.ids.PrepareStr("firstQuery"), c.Atoms().Text(labelFirstQuery).Keep()).Kind(c.ButtonKindPrimary).Extend().HoverText(tipFirstQuery).
			SendResp().HasPrimaryClicked() {
			inst.beginNotebook()
		}
		for range c.EnabledUi(inst.bus != nil).KeepIter() {
			if c.Button(inst.ids.PrepareStr("firstAsk"), c.Atoms().Text(labelAskChat).Keep()).Extend().HoverText(tipAskFirst).
				SendResp().HasPrimaryClicked() && inst.bus != nil {
				inst.askChat()
			}
		}
		label := docdoors.LabelOpenFile
		if busy {
			label = docdoors.LabelOpenFileBusy
		}
		for range c.EnabledUi(why == "" && !busy).KeepIter() {
			if c.Button(inst.ids.PrepareStr("emptyOpenFile"), c.Atoms().Text(label).Keep()).Extend().HoverText(tipFile).
				SendResp().HasPrimaryClicked() && why == "" && !busy {
				inst.openFile()
			}
		}
		if c.Button(inst.ids.PrepareStr("emptyOpenStored"), c.Atoms().Text(docdoors.LabelOpenStored).Keep()).Extend().HoverText(tipStored).
			SendResp().HasPrimaryClicked() {
			inst.showStored()
		}
	}
	if inst.bus == nil {
		// Why the two are greyed, beside them.
		weakLabel("A chat and a file need a host, and this window has none.")
	}
	c.AddSpace(emptyPageGap)
	for range c.HorizontalWrapped().KeepIter() {
		weakLabel("Or look at a sample:")
		for _, f := range samples.Names() {
			name := strings.TrimSuffix(f, ".md")
			if c.Button(inst.ids.PrepareStr("sample-"+name), c.Atoms().Text(name).Keep()).Kind(c.ButtonKindGhost).Extend().
				HoverText(sampleTips[name]).SendResp().HasPrimaryClicked() {
				inst.openSampleGesture(ctx, name)
			}
		}
	}
}

const (
	emptyPageTop = 24
	emptyPageGap = 12
)

// askChat opens a chat window with a question begun. The person ends the
// question and sends it (ADR-0430).
func (inst *App) askChat() {
	draft := "Write a notebook in the notebook window that is open. What it should find out: "
	if inst.nb != nil && len(inst.nb.Cells) > 0 {
		draft = "In the notebook " + inst.doc.name + ", open in the notebook window"
		if i := inst.cells.indexOf(inst.cells.selected); i >= 0 {
			draft += ", about " + cellTitle(inst.nb, i)
		}
		draft += ": "
	}
	cfg, err := buscodec.Encode(chatlaunch.ChatLaunch{Draft: draft})
	if err != nil {
		inst.fail(sourceHandOver, problems.Problem{Code: codeHandOverFailed, Cause: err, Message: "The question could not be handed to a chat, so no window was opened."})
		return
	}
	inst.openWindow(chatlaunch.AppId, chatlaunch.Kind, cfg, "Opening a chat…", "Opened a chat. End the question there and press Send.",
		"No chat was opened: the window host did not answer the request.")
}
