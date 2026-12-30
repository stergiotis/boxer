package chat

import (
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/llm/openaichat"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
)

const (
	// stepsShown is how many of the latest steps the waiting bubble lists
	// one by one; the earlier ones fold under one header.
	stepsShown = 8
	// stepsTextH bounds a step's arguments, result or reasoning; each
	// scrolls on its own.
	stepsTextH float32 = 160
	// waitShown is the least wait on the person a finished step names: a
	// shorter one was no decision of theirs, a grant issued without asking.
	waitShown = time.Second

	tipSteps = "What the model did this turn, as it happens: each model call and each tool call, with how long it took. Open a step for its arguments and what came back."
	tipStep  = "Open for what was sent and what came back."

	tipWaitingForYou = "The call waits on your decision — in the host's dialog, or as a proposal in the window — and the turn goes on once you decide."
)

var atomsCopyStep = c.Atoms().Text(icons.PhCopy + " Copy step").Keep()

// stepsNow is the running turn's steps, copied from the coordinator when it
// moved.
func (inst *App) stepsNow() (steps []turnStep) {
	p := inst.pending
	if p == nil || inst.coord == nil {
		return nil
	}
	if got, ver, changed := inst.coord.steps.snapshot(p.stepsVer); changed {
		p.steps, p.stepsVer = got, ver
	}
	return p.steps
}

// liveAnswer is the answer the running model call has written so far,
// empty when none runs or it has written none (ADR-0286 §SD4).
func liveAnswer(steps []turnStep) string {
	if n := len(steps); n > 0 && steps[n-1].kind == stepModel && !steps[n-1].done {
		return steps[n-1].content
	}
	return ""
}

// renderSteps lists the running turn's steps under the waiting line: the
// latest one by one, the earlier folded, each openable to its details.
func (inst *App) renderSteps() {
	steps := inst.stepsNow()
	if len(steps) == 0 {
		return
	}
	if oneModelCall(steps) {
		// The waiting line says what the one call is doing; a summary and
		// a step list would say it twice more. Its reasoning still shows.
		for range c.IdScope(inst.ids.PrepareStr("steps")) {
			for range c.IdScope(inst.ids.PrepareSeq(0)) {
				if inst.showsReasoning(&steps[0]) {
					inst.liveReasoning(0, steps[0].reasoning)
				}
			}
		}
		return
	}
	for range c.IdScope(inst.ids.PrepareStr("steps")) {
		summary, tokensUsed := stepsSummary(steps)
		tip := tipSteps
		if tokensUsed != "" {
			tip += "\n\nTokens so far: " + tokensUsed + "."
		}
		// The counts of calls are the harness's; the line says what follows
		// in the reader's words and keeps them in its hover.
		for range c.HoverText(tip + "\n\n" + summary + ".").KeepIter() {
			weak("What the model has done this turn:")
		}
		first := max(0, len(steps)-stepsShown)
		if first > 0 {
			for range c.CollapsingHeader(inst.ids.PrepareStr("earlier"), c.WidgetText().Text(plural(first, "earlier step")).Keep()).KeepIter() {
				for i := range first {
					inst.renderStep(i, &steps[i])
				}
			}
		}
		for i := first; i < len(steps); {
			if n := inst.routineRun(steps, i); n >= foldRun {
				// A run of routine steps folds under one line (ADR-0323
				// §SD7): what the person reads is what stands out.
				for range c.IdScope(inst.ids.PrepareStr("routine-run-" + strconv.Itoa(i))) {
					for range c.HoverText(tipFolded).KeepIter() {
						for range c.CollapsingHeader(inst.ids.PrepareStr("routine"), c.WidgetText().Text(levelMark(attention.LevelData)+" "+plural(n, "routine step")).Keep()).KeepIter() {
							for j := i; j < i+n; j++ {
								inst.renderStep(j, &steps[j])
							}
						}
					}
				}
				i += n
				continue
			}
			inst.renderStep(i, &steps[i])
			i++
		}
	}
}

// oneModelCall says the turn so far is one model call, still running and
// with no tool call before it: what a plain question's turn is throughout.
func oneModelCall(steps []turnStep) bool {
	return len(steps) == 1 && steps[0].kind == stepModel && !steps[0].done
}

// modelPhase is what a running model call is doing, in the words its step
// line uses.
func modelPhase(s *turnStep) string {
	switch {
	case s.held != "":
		return holdPhase(s)
	case s.circling:
		return "repeating itself, may be going in circles"
	case len(s.asking) > 0:
		return "asking for " + strings.Join(s.asking, ", ")
	case s.content != "":
		return "writing the answer"
	case s.reasoning != "":
		return "reasoning"
	}
	return "waiting for the answer"
}

// holdPhase is what a step the host holds back waits for.
func holdPhase(s *turnStep) string {
	left := max(time.Until(s.resumeAt), 0)
	return s.held + ", resuming in " + strconv.Itoa(int((left+time.Second-1)/time.Second)) + " s"
}

// heldNote is what a finished step's line says of the time the host's
// metering rules held it back.
func heldNote(s *turnStep) string {
	if !s.done || s.heldFor < waitShown {
		return ""
	}
	return " · held back by the host for " + duration(s.heldFor)
}

// foldRun is the least run of routine steps the trail folds.
const foldRun = 2

const tipFolded = "Routine steps — model calls and reads — folded: open to see them. The levels come from the host's table."

// routineRun is how many finished data-level steps start at i. The last
// step never folds: it is what the turn is doing. Neither does a step whose
// line says that something is off (standsOut).
func (inst *App) routineRun(steps []turnStep, i int) (n int) {
	for j := i; j < len(steps)-1; j++ {
		s := &steps[j]
		if !s.done || s.standsOut() || inst.stepLevel(s) != attention.LevelData {
			break
		}
		n++
	}
	return
}

// markedLine is a step's line behind its level's mark, in the reader's
// words (readerStepLine); a copy of the step keeps stepLine's.
func (inst *App) markedLine(s *turnStep) string {
	return levelMark(inst.stepLevel(s)) + " " + readerStepLine(s)
}

// stepsSummary is the steps in a line: calls by kind and refusals; and the
// tokens they used, for the line's hover.
func stepsSummary(steps []turnStep) (s string, tokensUsed string) {
	var models, tools, refused int
	var in, out int64
	for i := range steps {
		st := &steps[i]
		if st.kind == stepModel {
			models++
			in, out = in+int64(st.inTokens), out+int64(st.outTokens)
			continue
		}
		tools++
		if st.refused {
			refused++
		}
	}
	s = plural(models, "model call") + " · " + plural(tools, "tool call")
	if refused > 0 {
		s += " · " + strconv.Itoa(refused) + " refused"
	}
	if in+out > 0 {
		tokensUsed = tokens(in) + " in, " + tokens(out) + " out"
	}
	return
}

// renderStep is one step: its line, and under it, when opened, what was
// sent and what came back.
func (inst *App) renderStep(i int, s *turnStep) {
	for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
		if s.waitingOnPerson() {
			// Not working: waiting on a decision of the person's, in the
			// host's dialog or in the window.
			for range c.HoverText(tipWaitingForYou).KeepIter() {
				for rt := range c.RichTextLabelColored(color.Hex(styletokens.WarningDefault.AsHex()), color.Transparent, inst.markedLine(s)) {
					rt.Small()
				}
			}
			if s.args != "" {
				// What the decision is about, as the model sent it.
				for range c.CollapsingHeader(inst.ids.PrepareStr("asks"), c.WidgetText().Text("what it sent").Keep()).KeepIter() {
					inst.stepText("args", "arguments", s.args)
				}
			}
			c.RequestRepaintAfter(1.0)
			return
		}
		if !s.done {
			for range c.HorizontalTop().KeepIter() {
				c.Spinner().Send()
				c.LabelAtoms(c.Atoms().BeginRichText(inst.markedLine(s)).Small().End().Keep()).Selectable(false).Send()
			}
			if inst.showsReasoning(s) {
				inst.liveReasoning(i, s.reasoning)
			}
			c.RequestRepaint()
			return
		}
		if !s.hasDetail() {
			inst.stepLabel(s)
			return
		}
		for range c.HoverText(tipStep + "\n\n" + levelTip(inst.stepLevel(s))).KeepIter() {
			for range c.CollapsingHeader(inst.ids.PrepareStr("step"), c.WidgetText().Text(inst.markedLine(s)).Keep()).KeepIter() {
				inst.renderStepDetail(s)
			}
		}
	}
}

// showsReasoning says whether a running step draws its reasoning as it is
// written: until the answer starts, which shows under the trail, and while
// the window's setting has it on.
func (inst *App) showsReasoning(s *turnStep) bool {
	return inst.thinking && s.kind == stepModel && s.content == "" && s.reasoning != ""
}

// stepLabel is a step with nothing to open, in its tone.
func (inst *App) stepLabel(s *turnStep) {
	tone := styletokens.NeutralTextSecondary
	if s.refused || s.failed {
		tone = styletokens.ErrorDefault
	}
	for range c.HoverText(levelTip(inst.stepLevel(s))).KeepIter() {
		for rt := range c.RichTextLabelColored(color.Hex(tone.AsHex()), color.Transparent, inst.markedLine(s)) {
			rt.Small()
		}
	}
}

func (inst *turnStep) hasDetail() bool {
	return inst.args != "" || inst.result != "" || inst.content != "" || inst.reasoning != ""
}

// accountNoteTokens is the prompt size from which a prompt the server read
// in full is worth a word: below it the reading is not what the person
// waited for.
const accountNoteTokens = 2000

// accountNoteWait is the wait for a place in the server from which the
// wait is worth a word.
const accountNoteWait = 2 * time.Second

// accountNote is what a model step's line says of how the call's prompt
// was served (ADR-0420 (proposed) §SD5), empty for a call that continued
// the conversation's state without a wait and for a lane of which nothing
// can be told. First the model service's own count, which needs only the
// cached tokens a server reports: how much of the previous prompt was read
// again, and whether the server lost the state or the request changed what
// it had read, as a compaction does. Then the server's own account where
// it gives one: that it read the whole prompt, unless the count said so
// already; that it brought the state back; how long the call waited for a
// place.
func accountNote(s *turnStep) (note string) {
	a := s.account
	counted := false
	switch {
	case s.reread.Val >= accountNoteTokens:
		note += " · " + tokens(s.reread.Val) + " read again, state lost"
		counted = true
	case s.changed.Val >= accountNoteTokens:
		note += " · " + tokens(s.changed.Val) + " read again, request changed"
		counted = true
	}
	switch a.Served.Val {
	case openaichat.ServedRead:
		switch {
		case s.inTokens < accountNoteTokens:
		case counted:
			if a.ReadMs.Has && a.ReadMs.Val > 0 {
				note += " in " + duration(time.Duration(a.ReadMs.Val)*time.Millisecond)
			}
		default:
			note += " · read in full by the server"
			if a.ReadMs.Has && a.ReadMs.Val > 0 {
				note += " in " + duration(time.Duration(a.ReadMs.Val)*time.Millisecond)
			}
		}
	case openaichat.ServedRestored:
		note += " · state restored"
	}
	if q := time.Duration(a.QueueMs.Val) * time.Millisecond; a.QueueMs.Has && q >= accountNoteWait {
		note += " · waited " + duration(q) + " for the server"
	}
	return
}

// stepLine is a step in a line: what it is, how long it took or has run,
// and how it ended.
func stepLine(s *turnStep) (line string) {
	took := s.took
	if !s.done {
		took = time.Since(s.started)
	}
	switch s.kind {
	case stepCompact:
		line = icons.PhScissors + " compaction · " + s.name
		if !s.done {
			line += " · " + duration(took)
			if s.held != "" {
				line += " · " + holdPhase(s)
			}
		}
		line += heldNote(s)
	case stepModel:
		line = icons.PhRobot + " model, round " + strconv.Itoa(s.round+1) + " · " + duration(took)
		switch {
		case !s.done:
			line += " · " + modelPhase(s)
		case s.failed:
			line += " · failed"
		default:
			line += " · " + tokens(int64(s.inTokens)) + " in, " + tokens(int64(s.outTokens)) + " out" + accountNote(s)
			if s.tools > 0 {
				line += " · asked for " + plural(s.tools, "tool call")
			} else {
				line += " · answered"
			}
			line += waitNote(s) + circledNote(s)
		}
		line += heldNote(s)
	default:
		name := s.name
		if s.title != "" {
			name = s.title + " (" + s.name + ")"
		}
		if s.waitingOnPerson() {
			return icons.PhHourglassMedium + " " + name + " · waiting for you · " + duration(time.Since(s.waitSince))
		}
		line = icons.PhGear + " " + name + " · " + duration(took)
		switch {
		case !s.done:
			line += " · running"
		case s.refused:
			line += " · refused"
		}
		line += repeatNote(s)
		if s.waited >= waitShown {
			line += " · waited " + duration(s.waited) + " for you"
		}
	}
	return
}

// readerStepLine is a step in a line as the window draws it: what was
// done, how long it took or has run, and how it ended. The round, the
// tokens and the tool's name are in the step's details and its copy
// (stepLine).
func readerStepLine(s *turnStep) (line string) {
	took := s.took
	if !s.done {
		took = time.Since(s.started)
	}
	switch s.kind {
	case stepCompact:
		return stepLine(s)
	case stepModel:
		// What the model did, and how long it took once that is long
		// enough to matter; the calls it asked for follow as steps of
		// their own, and the count is in the step's details (stepLine).
		line = icons.PhRobot + " the model"
		if took >= waitShown {
			line += " · " + duration(took)
		}
		switch {
		case !s.done:
			line += " · " + modelPhase(s)
		case s.failed:
			line += " · failed"
		case s.tools == 1:
			line += " · chose the next step"
		case s.tools > 1:
			line += " · chose the next " + strconv.Itoa(s.tools) + " steps"
		default:
			line += " · answered"
		}
		return line + waitNote(s) + circledNote(s) + heldNote(s)
	}
	name := s.title
	if name == "" {
		name = readerLine(s.name)
	}
	if s.waitingOnPerson() {
		return icons.PhHourglassMedium + " " + name + " · waiting for you · " + duration(time.Since(s.waitSince))
	}
	line = icons.PhGear + " " + name + " · " + duration(took)
	switch {
	case !s.done:
		line += " · running"
	case s.refused:
		line += " · refused"
	}
	line += repeatNote(s)
	if s.waited >= waitShown {
		line += " · waited " + duration(s.waited) + " for you"
	}
	return
}

// renderStepDetail is what a step sent and got: a model call's text and
// reasoning, a tool call's arguments and result, each bounded and
// selectable, and Copy for the whole step.
func (inst *App) renderStepDetail(s *turnStep) {
	// The step as recorded: the tool's name, the round and the tokens.
	weak(stepLine(s))
	if s.activity != "" {
		weak(s.activity)
	}
	inst.stepText("content", "wrote", s.content)
	inst.stepText("reasoning", "reasoned", s.reasoning)
	inst.stepText("args", "arguments", s.args)
	if s.kind == stepCompact {
		inst.stepText("result", "why", s.result)
	} else if text, source, ok := unwrapUntrusted(s.result); ok {
		// The delimiters are for the model; the person reads the content
		// and where it came from. Copy step keeps what the model read.
		inst.stepText("result", "came back · untrusted, from "+source, text)
	} else {
		inst.stepText("result", "came back", s.result)
	}
	if s.hasDetail() && c.Button(inst.ids.PrepareStr("copy-step"), atomsCopyStep).Small().SendResp().HasPrimaryClicked() {
		inst.copyText("the step", stepCopy(s))
	}
}

// stepText draws one part of a step under its caption, in a scroll area of
// its own.
func (inst *App) stepText(key string, caption string, text string) {
	if text == "" {
		return
	}
	weak(caption)
	for range c.PushId(inst.ids.PrepareStr("step-" + key)).KeepIter() {
		for range c.ScrollArea().Vscroll(true).Hscroll(false).MaxHeight(stepsTextH).KeepIter() {
			c.LabelAtoms(c.Atoms().BeginRichText(text).Small().Monospace().End().Keep()).Wrap().Selectable(true).Send()
		}
	}
}

// stepCopy is a step as copied: its line and every part it has.
func stepCopy(s *turnStep) string {
	var b strings.Builder
	b.WriteString(stepLine(s))
	part := func(caption, text string) {
		if text != "" {
			b.WriteString("\n\n" + caption + ":\n" + text)
		}
	}
	part("line", s.activity)
	part("wrote", s.content)
	part("reasoned", s.reasoning)
	part("arguments", s.args)
	part("came back", s.result)
	return b.String()
}

// renderToolEntry is a landed tool call's line in the transcript, from the
// left edge as the thread's messages are, and its steps folded under
// Details.
func (inst *App) renderToolEntry(e *entry) {
	line := "⚙ " + readerLine(e.text)
	level := attention.LevelData
	for i := len(e.steps) - 1; i >= 0; i-- {
		if e.steps[i].kind == stepTool {
			// The tool call's level, as its step had it (ADR-0323): a
			// routine call stays weak, one above it reads at full strength.
			level = inst.stepLevel(&e.steps[i])
			line = levelMark(level) + " " + line
			break
		}
	}
	refused := false
	for i := range e.steps {
		refused = refused || (e.steps[i].kind == stepTool && (e.steps[i].refused || e.steps[i].failed))
	}
	for range c.HoverText(levelTip(level) + "\n\nAs recorded: " + e.text).KeepIter() {
		switch {
		case refused:
			// A refusal usually names a setting to change: the line the
			// person has to read, not one to skim past.
			c.LabelAtoms(c.Atoms().BeginRichTextColored(color.Hex(styletokens.ErrorDefault.AsHex()), color.Transparent, line).Small().End().Keep()).
				Wrap().Selectable(true).Send()
		case level > attention.LevelData:
			c.LabelAtoms(c.Atoms().BeginRichText(line).Small().Italics().End().Keep()).Wrap().Selectable(false).Send()
		default:
			c.LabelAtoms(c.Atoms().BeginRichText(line).Small().Weak().Italics().End().Keep()).Wrap().Selectable(false).Send()
		}
	}
	if len(e.steps) == 0 {
		return
	}
	for range c.IdScope(inst.ids.PrepareStr("tool-steps")) {
		for range c.CollapsingHeader(inst.ids.PrepareStr("details"), c.WidgetText().Text("Details").Keep()).KeepIter() {
			for i := range e.steps {
				s := &e.steps[i]
				for range c.IdScope(inst.ids.PrepareSeq(uint64(i))) {
					for rt := range c.RichTextLabel(inst.markedLine(s)) {
						rt.Small().Strong()
					}
					inst.renderStepDetail(s)
				}
			}
		}
	}
}

// duration is a step's time as the person reads it.
func duration(d time.Duration) string {
	if d < time.Second {
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + " s"
}
