package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/stergiotis/boxer/public/storage/recordstore/evidence/anchor"

	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/queryengine"
	"github.com/stergiotis/boxer/public/llm/openaichat"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// The driver's seams (ADR-0310 §SD2): the turn loop is split at the points
// the harness design names, each a declared composition shape of package
// harness, with the compile-date behaviour as the only element until a
// profile selects another. Order is a declared position on each element,
// never the order of registration.
//
//   - pre-step injection, a chain: what the host tells the model before the
//     person's message; the context injector is its one element, and what
//     it composes is written to the journal as note entries.
//   - request configuration, a chain: how one round's request is shaped
//     from the projection; what settled since the last round (chat_async.go),
//     the round's tools and label, superseding stale read results
//     (chat_supersede.go), compaction (chat_compact.go), then the last round.
//   - request-error recovery, a first claim: what a failed model call
//     means for the turn; one claimant maps an error after tool activity
//     to a stopped turn.
//   - tool mode, a slot: how a reply's tool calls run; sequential.
//   - turn stopping, a guard: whether the turn goes on after a reply,
//     combined by maximum over stopVerdictContinue < stopVerdictAnswered <
//     stopVerdictStopped.
//
// The journal is the only input (ADR-0308 §SD3): every message the model
// receives is the projection of the entries written so far.

// contextFormE is how a context item reads: a snapshot says where
// something stands, a notice says what changed.
type contextFormE uint8

const (
	contextFormSnapshot contextFormE = iota
	contextFormNotice
)

func (inst contextFormE) String() string {
	if inst == contextFormNotice {
		return agentrun.FormNotice
	}
	return agentrun.FormSnapshot
}

// contextItem is one thing the host tells the model at the start of a
// turn, with the source it came from.
type contextItem struct {
	source string
	form   contextFormE
	text   string
}

// contextSource is one source of mid-turn context: compose returns its
// text when it is news to the model and nothing otherwise. Each source
// keeps its own "told" watermark; the injector decides nothing about news
// beyond asking the sources in order. A watermark advances when the note
// is composed; a turn that ends without an answer puts it back (untell),
// since the turn's notes leave the projection with it and the model
// never read them. The changes notice is the host's to repeat: its
// watermark is the task's, kept by the dispatcher per turn asked.
type contextSource struct {
	name    string
	form    contextFormE
	compose func(ctx context.Context, inst *coordinator, turn string) (text string)
}

// contextSources are the sources in the order the model reads their items.
var contextSources = []contextSource{
	{name: "apps", form: contextFormSnapshot, compose: func(ctx context.Context, inst *coordinator, _ string) string { return inst.appsNote(ctx) }},
	{name: "desktop", form: contextFormSnapshot, compose: func(ctx context.Context, inst *coordinator, _ string) string { return inst.desktopNote(ctx) }},
	{name: "ceiling", form: contextFormSnapshot, compose: func(_ context.Context, inst *coordinator, _ string) string { return inst.ceilingNote() }},
	{name: "artefact", form: contextFormSnapshot, compose: func(_ context.Context, inst *coordinator, _ string) string { return inst.artefactNote() }},
	{name: "pixels", form: contextFormNotice, compose: func(_ context.Context, inst *coordinator, _ string) string { return inst.pixelsNote() }},
	{name: "changes", form: contextFormNotice, compose: func(ctx context.Context, inst *coordinator, turn string) string { return inst.changesNote(ctx, turn) }},
}

// toldMarks are the snapshot sources' watermarks as they stood before a
// turn composed its notes, and how many cuts the history had: what untell
// puts back when the turn ends unanswered.
type toldMarks struct {
	ceiling     agent.Ceiling
	ceilingOnce bool
	art         int
	artN        bool
	pix         pixelPolicy
	pixOnce     bool
	pixSees     bool
	apps        string
	desk        string
	cuts        int
}

// toldNow reads the watermarks.
func (inst *coordinator) toldNow() (m toldMarks) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return toldMarks{ceiling: inst.told, ceilingOnce: inst.toldOnce, art: inst.artTold, artN: inst.artToldN,
		pix: inst.pix.told, pixOnce: inst.pix.toldOnce, pixSees: inst.pix.toldSees, apps: inst.appsTold, desk: inst.deskTold, cuts: inst.cuts}
}

// untell puts the watermarks back as they stood before the turn, so the
// notes the turn composed are composed again for the next: the turn's
// entries left the projection unread. A watermark cleared since — by a
// compaction, which re-tells the snapshots — stays cleared; and after a cut
// made in the turn the marks before it are stale too, since the cut took
// the notes that carried them, so every snapshot is news again.
func (inst *coordinator) untell(m toldMarks) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.cuts != m.cuts {
		inst.toldOnce, inst.artToldN, inst.pix.toldOnce = false, false, false
		inst.appsTold, inst.deskTold = "", ""
		return
	}
	if inst.appsTold != "" {
		inst.appsTold = m.apps
	}
	if inst.deskTold != "" {
		inst.deskTold = m.desk
	}
	if inst.toldOnce {
		inst.told, inst.toldOnce = m.ceiling, m.ceilingOnce
	}
	if inst.artToldN {
		inst.artTold, inst.artToldN = m.art, m.artN
	}
	if inst.pix.toldOnce {
		inst.pix.told, inst.pix.toldOnce, inst.pix.toldSees = m.pix, m.pixOnce, m.pixSees
	}
}

// inject is what the host tells the model before the person's message
// this turn: every source's item that is news, in the sources' order.
func (inst *coordinator) inject(ctx context.Context, turn string) (items []contextItem) {
	for _, src := range contextSources {
		if text := src.compose(ctx, inst, turn); text != "" {
			items = append(items, contextItem{source: src.name, form: src.form, text: text})
		}
	}
	return
}

// injectState is what pre-step injection shapes: the note entries the
// turn writes before the person's message.
type injectState struct {
	ctx   context.Context
	coord *coordinator
	turn  string
	notes []agentrun.Entry
}

// injectContext composes the context items as note entries.
func injectContext(s *injectState) {
	for _, it := range s.coord.inject(s.ctx, s.turn) {
		s.notes = append(s.notes, agentrun.Entry{Kind: agentrun.KindNote, Name: it.source, Form: it.form.String(), Body: it.text, Turn: s.turn, Label: harnessLabel()})
	}
}

// completerI is what a turn's rounds complete through: the host's model
// over the bus (*llm.Client, ADR-0254), a fake in tests.
type completerI interface {
	Complete(ctx context.Context, req llm.Request) (res llm.Response, err error)
}

var _ completerI = (*llm.Client)(nil)

// streamingCompleterI is a completer that hands on the answer as the model
// writes it (ADR-0286 §SD4). Optional: a completer without it is called
// plain, and the running step waits for the whole answer.
type streamingCompleterI interface {
	CompleteStreaming(ctx context.Context, req llm.Request, onDelta func(llm.Delta)) (res llm.Response, err error)
}

var _ streamingCompleterI = (*llm.Client)(nil)

// stateKeeperI is a completer that also speaks for the model service's
// table of states (ADR-0420 (proposed) §SD3, §SD4): how many names beside
// a conversation's own are wanted on each lane, and the word that this
// window has finished with a name. Optional: without it the conversation
// counts its own states alone and releases nothing.
type stateKeeperI interface {
	States(ctx context.Context, conversation string) (lanes []llm.LaneStates, err error)
	Release(names ...string)
}

var _ stateKeeperI = (*llm.Client)(nil)

// requestState is one round's request as the configuration chain shapes
// it: the projected messages under the Pixels setting, the tools, the
// label, and what the next turn declares left out.
type requestState struct {
	ctx context.Context
	// jctx is the context journal writes run under (journalCtx).
	jctx    context.Context
	coord   *coordinator
	cli     completerI
	w       *agentrun.Writer
	req     llm.Request
	round   int
	limit   int
	parent  string
	omitTo  int
	msgs    []openaichat.Message
	batch   projection.Batch
	digest  string
	confine bool
	err     error
	// forced says the round asks again after a last round whose reply
	// called tools in spite of its note: the choice is taken from the
	// model as well (configureLastRound).
	forced bool
	// lastRound is the ordinal of the last-round note the round wrote,
	// to drop after the call.
	lastRound uint32
}

// configureRound binds the Pixels setting (ADR-0287 §SD1), declares the
// tools, projects the journal and gives the request the round's messages,
// label, parent and round.
func configureRound(s *requestState) {
	if s.err != nil {
		return
	}
	if s.confine, s.err = s.coord.bindPixelsJournal(s.jctx, s.w); s.err != nil {
		return
	}
	tools := s.coord.tools(s.ctx)
	if s.err = s.coord.syncTools(s.jctx, s.w, tools); s.err != nil {
		return
	}
	if s.batch, s.msgs, s.digest, s.err = s.coord.project(s.ctx, s.w); s.err != nil {
		return
	}
	s.req.Messages, s.req.Tools, s.req.Sensitivity, s.req.ParentCallId, s.req.Round = s.msgs, tools, s.coord.sensitivity(), s.parent, uint32(s.round)
	if s.confine {
		s.req.Sensitivity = queryengine.SensitivityConfined
	}
	// The turn's lane, chosen at its first round and held for the rest
	// (ADR-0410 §SD6), before the label marks the route it is exposed to.
	if s.round == 0 {
		var c laneChoice
		purposeOf := lanePurposeTurn
		if isSubrunPurpose(s.req.Purpose) {
			purposeOf = s.req.Purpose
		}
		if c, s.err = s.coord.chooseLane(purposeOf, s.batch.Label(), s.req.Sensitivity == queryengine.SensitivityConfined); s.err != nil {
			return
		}
		s.coord.useLane(c)
	} else if lane := s.coord.laneNow(); s.coord.laneOf(lane).configured && s.req.Sensitivity == queryengine.SensitivityConfined && !s.coord.laneOf(lane).local {
		purposeOf := lanePurposeTurn
		if isSubrunPurpose(s.req.Purpose) {
			purposeOf = s.req.Purpose
		}
		if _, s.err = s.coord.turnLane(purposeOf, s.batch.Label(), true); s.err != nil {
			return
		}
	}
	// The request's tier, for the route's clearance (ADR-0312 §SD2) and
	// for the calls its reply asks for (§SD4), and the profile and route
	// ids for the call's row (ADR-0310 §SD4).
	tier := s.coord.requestLabel(s.batch).Tier
	s.req.Tier = uint8(tier)
	s.coord.mu.Lock()
	s.coord.curTier = tier
	s.coord.mu.Unlock()
	s.req.Profile, s.req.Route = s.coord.profileRef()
	s.req.Route = s.coord.laneNow()
}

// roundsLowAt is how many rounds, the running one among them, are left when
// the host tells the model its rounds are running low: a fifth of the limit,
// at least three, so a plan that will not fit has rounds left to ask for
// more and to use them.
func roundsLowAt(limit int) int {
	return max(3, limit/5)
}

// configureRoundsLow tells the model, once roundsLowAt rounds are left, how
// many it has and that request_access asks for more. It is a notice kept in
// the history: the model has no other count of its rounds unless its clock
// is on, and the last round, where it learns of the limit otherwise, can
// call no tool to ask. A turn whose rounds the person extends reaches the
// mark again and is told again. A run without request_access is not told.
func configureRoundsLow(s *requestState) {
	if s.err != nil || s.forced {
		return
	}
	left := s.limit - s.round
	if left != roundsLowAt(s.limit) || left >= s.limit {
		return
	}
	offered := false
	for i := range s.req.Tools {
		if s.req.Tools[i].Name == "request_access" {
			offered = true
			break
		}
	}
	if !offered {
		return
	}
	body := "This turn has " + strconv.Itoa(left) + " of its " + strconv.Itoa(s.limit) + " rounds of tool calls left, this one among them. " + roundsLowNote
	if _, s.err = s.coord.append(s.jctx, s.w, agentrun.Entry{Kind: agentrun.KindNote, Name: "rounds-low", Form: contextFormNotice.String(), Body: body, Turn: s.req.Turn, Label: harnessLabel()}); s.err != nil {
		return
	}
	if s.batch, s.msgs, s.digest, s.err = s.coord.project(s.ctx, s.w); s.err != nil {
		return
	}
	s.req.Messages = s.msgs
}

// configureLastRound asks the model to answer on the last round: a note
// written for this call only, dropped after it, so it does not join the
// history the next turn resends. At first the note is the whole of it:
// the tools and the tool choice go out as on every other round, so the
// request still begins as the round before it did. Naming the choice
// "none" is what some servers render by leaving the tools out of the
// prompt, which changes it from the start and costs a cached prefix or a
// kept conversation's state. That price is paid only for a model that
// calls a tool all the same: its reply is not kept and the round is asked
// once more with the choice named (requestState.forced), so the turn
// still ends in an answer; calls on that round stop it
// (stopOnLastRoundCalls). The host saw the note, so the next turn
// declares it left out (ADR-0264 §SD3).
func configureLastRound(s *requestState) {
	if s.err != nil || s.round != s.limit-1 {
		return
	}
	written, err := s.coord.append(s.jctx, s.w, agentrun.Entry{Kind: agentrun.KindNote, Name: "last-round", Form: "once", Body: lastRoundNote, Turn: s.req.Turn, Label: harnessLabel()})
	if err != nil {
		s.err = err
		return
	}
	s.lastRound = written[0].Ordinal
	if s.batch, s.msgs, s.digest, s.err = s.coord.project(s.ctx, s.w); s.err != nil {
		return
	}
	s.req.Messages = s.msgs
	if s.forced && len(s.req.Tools) > 0 {
		// A tool choice names the tools it is about; without any the
		// wire form refuses it.
		s.req.ToolChoice = "none"
	}
	s.omitTo = len(s.msgs)
}

// recoverState is a failed model call: the error and how many tool calls
// the turn had made.
type recoverState struct {
	err      error
	activity int
}

// recovery is what a claimant makes of the failure: a stopped turn with
// the reason, which keeps the calls it made shown.
type recovery struct {
	stopped string
}

// stopAfterActivity claims a model error after tool activity: the turn is
// stopped, not failed, since its calls happened; a cancel is the person's
// and fails the turn as before.
func stopAfterActivity(s recoverState) (r recovery, claimed bool) {
	if s.activity == 0 || errors.Is(s.err, context.Canceled) {
		return
	}
	return recovery{stopped: failureReason(s.err)}, true
}

// stopVerdictE is the turn-stopping guard's lattice.
type stopVerdictE uint8

const (
	stopVerdictContinue stopVerdictE = iota
	// stopVerdictAnswered is a reply without tool calls: the turn's answer.
	stopVerdictAnswered
	// stopVerdictStopped ends the turn without an answer.
	stopVerdictStopped
)

// stopState is a reply as the guard sees it.
type stopState struct {
	toolCalls int
	lastRound bool
}

func stopWhenAnswered(s stopState) (v stopVerdictE, err error) {
	v = stopVerdictContinue
	if s.toolCalls == 0 {
		v = stopVerdictAnswered
	}
	return
}

// stopOnLastRoundCalls stops a turn whose model calls tools on the last
// round it gets: it was told no tool can be called and then left no
// choice (configureLastRound), so only a model that ignores tool_choice
// gets here, and the calls are not made.
func stopOnLastRoundCalls(s stopState) (v stopVerdictE, err error) {
	v = stopVerdictContinue
	if s.toolCalls > 0 && s.lastRound {
		v = stopVerdictStopped
	}
	return
}

// roundState is a reply's tool calls as the tool mode runs them: each
// call's intent before it leaves, its outcome after, and the screenshots
// the round showed after every result.
type roundState struct {
	ctx context.Context
	// jctx is the context journal writes run under (journalCtx).
	jctx     context.Context
	coord    *coordinator
	w        *agentrun.Writer
	turn     string
	round    int
	reply    llm.Response
	progress func(round int, doing string)
	out      *turnResult
	err      error
}

// toolModeI runs a reply's tool calls.
type toolModeI interface {
	run(s *roundState)
}

// sequentialTools runs the calls one after another, in the reply's order
// (ADR-0427 (proposed)).
//
// A journal append costs about the same whatever it holds, so what a call
// leaves to record, its endorsement and its outcome, is written with the
// next call's intent, in that order and in one append, and with the
// round's screenshots after the last call. An intent is still recorded
// before its call leaves, and an outcome before the call after it does.
//
// A turn that ended while a call ran makes none of the calls after it: a
// call a tool runs in this process does not see the turn's context, and
// would be made after the person stopped the turn.
type sequentialTools struct{}

var _ toolModeI = sequentialTools{}

func (sequentialTools) run(s *roundState) {
	coord := s.coord
	// carry is what the call before left to record; follow is that call's
	// pending work, watched once its outcome is written, so a completed
	// entry never precedes it.
	var carry []agentrun.Entry
	var follow *pendingCall
	flush := func(more ...agentrun.Entry) (written []agentrun.Entry) {
		entries := append(carry, more...)
		if len(entries) == 0 {
			return
		}
		if written, s.err = coord.append(s.jctx, s.w, entries...); s.err != nil {
			return nil
		}
		carry = nil
		if follow != nil {
			coord.watch(s.w, *follow)
			follow = nil
		}
		return
	}
	for i, tc := range s.reply.ToolCalls {
		if cerr := s.ctx.Err(); cerr != nil {
			// The call that ran is recorded; the rest are not made.
			if flush(); s.err == nil {
				s.err = cerr
			}
			return
		}
		if s.progress != nil {
			title, _ := coord.peekCall(tc)
			s.progress(s.round, title)
		}
		coord.setStage(stageTool)
		o := toolOrigin{turn: s.turn, modelCall: s.reply.CallId, index: i, toolCall: tc.Id, call: &callFrame{}}
		effect := coord.effectOf(s.ctx, tc.Name, tc.Arguments)
		// The intent names the task the call runs under, so law L15 can
		// match a grant to the calls it admitted.
		written := flush(agentrun.Entry{Kind: agentrun.KindIntent, Key: o.key(), Name: tc.Name, Arguments: tc.Arguments,
			Effect: effect, Form: coord.handle(), Turn: s.turn, Label: harnessLabel()})
		if s.err != nil {
			return
		}
		o.journal = llm.JournalKey(s.w.Run().Id, written[len(written)-1].Ordinal)
		title, sig := coord.peekCall(tc)
		step := coord.steps.begin(turnStep{kind: stepTool, round: s.round, name: tc.Name, title: title, call: sig, args: indentArgs(tc.Arguments), effect: effect})
		content, activity := coord.exec(s.ctx, o, tc)
		pending := o.call.pendingNow()
		form := activity
		if pending != nil {
			form = agentrun.FormPending
		}
		coord.steps.finish(step, func(st *turnStep) {
			st.result, st.activity, st.refused = clip(content, stepResultMax), activity, strings.HasPrefix(content, "error:") || callRefused(content)
		})
		s.out.activity = append(s.out.activity, activity)
		pendingKey := ""
		if pending != nil {
			pendingKey = pending.key
		}
		s.out.pending = append(s.out.pending, pendingKey)
		untrusted, confined := o.call.untrustedNow(), coord.confinedNow()
		writer, decided := o.call.writerNow()
		if effect == agentrun.EffectConsequential && decided == endorsedByPerson && callCompleted(content) {
			// The person decided this call in the dispatcher's dialog: that
			// gesture is the endorsement (ADR-0311 §SD3, law L15), recorded
			// before the outcome is. A call the grant admitted without
			// asking has no entry of its own; the grant's answered entry is
			// the consent in force.
			var en agentrun.Entry
			if en, s.err = endorseEntry(o.key(), s.turn, tc.Arguments, effect); s.err != nil {
				return
			}
			carry = append(carry, en)
		}
		carry = append(carry, agentrun.Entry{Kind: agentrun.KindOutcome, Key: o.key(), Name: tc.Id, Role: projection.RoleTool, Body: content,
			Form: form, Turn: s.turn, Label: outcomeLabel(untrusted, confined, coord.confinedTier).Join(writer.label), WriterRun: writer.run, WriterTurn: writer.turn, WriterOrdinal: writer.ordinal})
		follow = pending
	}
	if e, ok := coord.takeShownEntry(s.turn); ok {
		// After every tool result of the round, which must follow the
		// calls directly.
		carry = append(carry, e)
	}
	flush()
}

// maxParallelReads bounds concurrent read-only tool calls within one batch of
// parallelReadsTools.
const maxParallelReads = 8

// parallelReadsTools executes contiguous batches of parallel-safe read-only
// tool calls concurrently while keeping mutations and non-parallel-safe calls
// strictly sequential. Every intent in a batch is recorded in the journal
// before any call in that batch runs, and outcomes, steps, and activity lines
// are recorded in exact reply order.
type parallelReadsTools struct{}

var _ toolModeI = parallelReadsTools{}

func (parallelReadsTools) run(s *roundState) {
	coord := s.coord
	var carry []agentrun.Entry
	var follows []pendingCall
	flush := func(more ...agentrun.Entry) (written []agentrun.Entry) {
		entries := append(carry, more...)
		if len(entries) == 0 {
			return
		}
		if written, s.err = coord.append(s.jctx, s.w, entries...); s.err != nil {
			return nil
		}
		carry = nil
		for _, f := range follows {
			coord.watch(s.w, f)
		}
		follows = nil
		return
	}

	calls := s.reply.ToolCalls
	for i := 0; i < len(calls); {
		if cerr := s.ctx.Err(); cerr != nil {
			if flush(); s.err == nil {
				s.err = cerr
			}
			return
		}
		// Find contiguous run of parallel-safe read calls starting at i.
		end := i
		for end < len(calls) && coord.isParallelSafeCall(s.ctx, calls[end]) {
			end++
		}
		if end-i < 2 {
			// Single call (read or non-read): execute sequentially.
			tc := calls[i]
			if s.progress != nil {
				title, _ := coord.peekCall(tc)
				s.progress(s.round, title)
			}
			coord.setStage(stageTool)
			o := toolOrigin{turn: s.turn, modelCall: s.reply.CallId, index: i, toolCall: tc.Id, call: &callFrame{}}
			effect := coord.effectOf(s.ctx, tc.Name, tc.Arguments)
			written := flush(agentrun.Entry{Kind: agentrun.KindIntent, Key: o.key(), Name: tc.Name, Arguments: tc.Arguments,
				Effect: effect, Form: coord.handle(), Turn: s.turn, Label: harnessLabel()})
			if s.err != nil {
				return
			}
			o.journal = llm.JournalKey(s.w.Run().Id, written[len(written)-1].Ordinal)
			title, sig := coord.peekCall(tc)
			step := coord.steps.begin(turnStep{kind: stepTool, round: s.round, name: tc.Name, title: title, call: sig, args: indentArgs(tc.Arguments), effect: effect})
			content, activity := coord.exec(s.ctx, o, tc)
			pending := o.call.pendingNow()
			form := activity
			if pending != nil {
				form = agentrun.FormPending
			}
			coord.steps.finish(step, func(st *turnStep) {
				st.result, st.activity, st.refused = clip(content, stepResultMax), activity, strings.HasPrefix(content, "error:") || callRefused(content)
			})
			s.out.activity = append(s.out.activity, activity)
			pendingKey := ""
			if pending != nil {
				pendingKey = pending.key
			}
			s.out.pending = append(s.out.pending, pendingKey)
			untrusted, confined := o.call.untrustedNow(), coord.confinedNow()
			writer, decided := o.call.writerNow()
			if effect == agentrun.EffectConsequential && decided == endorsedByPerson && callCompleted(content) {
				var en agentrun.Entry
				if en, s.err = endorseEntry(o.key(), s.turn, tc.Arguments, effect); s.err != nil {
					return
				}
				carry = append(carry, en)
			}
			carry = append(carry, agentrun.Entry{Kind: agentrun.KindOutcome, Key: o.key(), Name: tc.Id, Role: projection.RoleTool, Body: content,
				Form: form, Turn: s.turn, Label: outcomeLabel(untrusted, confined, coord.confinedTier).Join(writer.label), WriterRun: writer.run, WriterTurn: writer.turn, WriterOrdinal: writer.ordinal})
			if pending != nil {
				follows = append(follows, *pending)
			}
			i++
			continue
		}

		// Batch of >= 2 parallel-safe read calls [i, end).
		n := end - i
		if s.progress != nil {
			title, _ := coord.peekCall(calls[i])
			if title == "" {
				title = "Running " + strconv.Itoa(n) + " reads in parallel"
			} else {
				title += " (+" + strconv.Itoa(n-1) + " parallel)"
			}
			s.progress(s.round, title)
		}
		coord.setStage(stageTool)
		origins := make([]toolOrigin, n)
		intents := make([]agentrun.Entry, n)
		effects := make([]string, n)
		steps := make([]int, n)
		handle := coord.handle()
		for k := 0; k < n; k++ {
			idx := i + k
			tc := calls[idx]
			o := toolOrigin{turn: s.turn, modelCall: s.reply.CallId, index: idx, toolCall: tc.Id, call: &callFrame{}}
			eff := coord.effectOf(s.ctx, tc.Name, tc.Arguments)
			origins[k] = o
			effects[k] = eff
			intents[k] = agentrun.Entry{Kind: agentrun.KindIntent, Key: o.key(), Name: tc.Name, Arguments: tc.Arguments,
				Effect: eff, Form: handle, Turn: s.turn, Label: harnessLabel()}
		}
		carryLen := len(carry)
		written := flush(intents...)
		if s.err != nil {
			return
		}
		for k := 0; k < n; k++ {
			tc := calls[i+k]
			origins[k].journal = llm.JournalKey(s.w.Run().Id, written[carryLen+k].Ordinal)
			title, sig := coord.peekCall(tc)
			steps[k] = coord.steps.begin(turnStep{kind: stepTool, round: s.round, name: tc.Name, title: title, call: sig, args: indentArgs(tc.Arguments), effect: effects[k]})
		}
		type batchResult struct {
			content  string
			activity string
		}
		results := make([]batchResult, n)
		sem := make(chan struct{}, min(n, maxParallelReads))
		coord.enterReadBatch()
		var wg sync.WaitGroup
		for k := 0; k < n; k++ {
			wg.Add(1)
			go func(k int) { //boxer:lint disable=CS017 reason="bounded read-only tool fan-out joined synchronously by wg.Wait before returning"
				defer wg.Done()
				defer func() {
					if r := recover(); r != nil {
						results[k] = batchResult{content: fmt.Sprintf("error: tool panicked: %v", r), activity: "tool panic"}
					}
				}()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-s.ctx.Done():
					results[k] = batchResult{content: "error: cancelled", activity: "cancelled"}
					return
				}
				if s.ctx.Err() != nil {
					results[k] = batchResult{content: "error: cancelled", activity: "cancelled"}
					return
				}
				c, a := coord.exec(s.ctx, origins[k], calls[i+k])
				results[k] = batchResult{content: c, activity: a}
			}(k)
		}
		wg.Wait()
		coord.leaveReadBatch()
		for k := 0; k < n; k++ {
			tc := calls[i+k]
			o := origins[k]
			content, activity := results[k].content, results[k].activity
			pending := o.call.pendingNow()
			form := activity
			if pending != nil {
				form = agentrun.FormPending
			}
			coord.steps.finish(steps[k], func(st *turnStep) {
				st.result, st.activity, st.refused = clip(content, stepResultMax), activity, strings.HasPrefix(content, "error:") || callRefused(content)
			})
			s.out.activity = append(s.out.activity, activity)
			pendingKey := ""
			if pending != nil {
				pendingKey = pending.key
			}
			s.out.pending = append(s.out.pending, pendingKey)
			untrusted, confined := o.call.untrustedNow(), coord.confinedNow()
			writer, _ := o.call.writerNow()
			carry = append(carry, agentrun.Entry{Kind: agentrun.KindOutcome, Key: o.key(), Name: tc.Id, Role: projection.RoleTool, Body: content,
				Form: form, Turn: s.turn, Label: outcomeLabel(untrusted, confined, coord.confinedTier).Join(writer.label), WriterRun: writer.run, WriterTurn: writer.turn, WriterOrdinal: writer.ordinal})
			if pending != nil {
				follows = append(follows, *pending)
			}
		}
		i = end
	}
	if e, ok := coord.takeShownEntry(s.turn); ok {
		carry = append(carry, e)
	}
	flush()
}

// toolModeByName resolves a ProfileT.ToolMode name to its toolModeI runner.
func toolModeByName(name string) (m toolModeI, ok bool) {
	switch name {
	case ToolModeSequential:
		return sequentialTools{}, true
	case ToolModeParallelReads:
		return parallelReadsTools{}, true
	}
	return nil, false
}

// toolModeNames lists the tool modes supported by this build.
func toolModeNames() []string {
	return []string{ToolModeSequential, ToolModeParallelReads}
}

// turnSeams are the driver's seams with their elements.
type turnSeams struct {
	inject    harness.Chain[injectState]
	configure harness.Chain[requestState]
	recover   harness.FirstClaim[recoverState, recovery]
	toolMode  harness.Slot[toolModeI]
	stop      harness.Guards[stopState, stopVerdictE]
}

// turnSeamsNow are the seams as this build composes them; a composition
// that does not validate is a programming error.
var turnSeamsNow = sync.OnceValue(func() (s turnSeams) {
	var err error
	if s.inject, err = harness.NewChain(harness.Element[func(*injectState)]{Name: "context", Order: 10, Fn: injectContext}); err != nil {
		panic(err)
	}
	if s.configure, err = harness.NewChain(
		harness.Element[func(*requestState)]{Name: "completions", Order: 5, Fn: configureCompletions},
		harness.Element[func(*requestState)]{Name: "round", Order: 10, Fn: configureRound},
		harness.Element[func(*requestState)]{Name: "supersede", Order: 12, Fn: configureSupersede},
		harness.Element[func(*requestState)]{Name: "compact", Order: 15, Fn: configureCompaction},
		harness.Element[func(*requestState)]{Name: "rounds-low", Order: 18, Fn: configureRoundsLow},
		harness.Element[func(*requestState)]{Name: "last-round", Order: 20, Fn: configureLastRound}); err != nil {
		panic(err)
	}
	if s.recover, err = harness.NewFirstClaim(harness.Element[func(recoverState) (recovery, bool)]{Name: "stop-after-activity", Order: 10, Fn: stopAfterActivity}); err != nil {
		panic(err)
	}
	s.toolMode = harness.NewSlot[toolModeI](ToolModeSequential, sequentialTools{})
	if s.stop, err = harness.NewGuards(stopVerdictStopped,
		harness.Element[func(stopState) (stopVerdictE, error)]{Name: "answered", Fn: stopWhenAnswered},
		harness.Element[func(stopState) (stopVerdictE, error)]{Name: "last-round-calls", Fn: stopOnLastRoundCalls}); err != nil {
		panic(err)
	}
	return
})

// runTurn is one turn: the person's message and the host's notes are
// written to the journal, then model calls and tool calls until the model
// answers without a tool or the rounds run out; the last round offers no
// tools, so the model answers with what it has. req carries the turn's
// ids and the person's message as its last message; every message the
// model receives is projected from the journal. progress, when set, hears
// each round as it starts and each tool call, by its title, as it runs.
func runTurn(ctx context.Context, cli completerI, coord *coordinator, req llm.Request, progress func(round int, doing string)) (out *turnResult, err error) {
	seams := turnSeamsNow()
	out = &turnResult{}
	coord.steps.reset()
	coord.mu.Lock()
	coord.answered = nil
	// What a sub-run this turn starts calls the model through.
	coord.completer = cli
	coord.mu.Unlock()
	coord.beginPixelTurn()
	defer func() {
		out.steps, _, _ = coord.steps.snapshot(0)
	}()
	// The journal is written under a context a Stop does not end: what
	// happened is recorded whether or not the person waited for it.
	// It is the scope's tail: it ends only when the host abandons the
	// window's drain (ADR-0322, proposed).
	jctx := coord.scope.Tail(ctx)
	leave, entered := coord.enterTurn()
	if !entered {
		// The conversation moved on before the turn began: nothing is
		// written for a turn that will not be shown.
		err = eb.Build().Str("conversation", coord.conversation).Errorf("the conversation was replaced")
		return
	}
	defer leave()
	// The images the person sends with this message are reported before
	// anything of the turn is written: a send the host does not record
	// leaves no entry (ADR-0385 §SD4).
	var sent *agentrun.Entry
	if names := coord.takeOutgoing(req.Turn); len(names) > 0 && len(req.Messages) > 0 {
		e, serr := coord.sentEntry(ctx, req.Turn, req.Messages[len(req.Messages)-1].Content, names)
		if serr != nil {
			return out, serr
		}
		sent = &e
	}
	w, err := coord.openJournal(jctx, req.Retain)
	if err != nil {
		return
	}
	if err = coord.syncSections(jctx, w); err != nil {
		return
	}
	marks := coord.toldNow()
	in := injectState{ctx: ctx, coord: coord, turn: req.Turn}
	seams.inject.Apply(&in)
	text := ""
	if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == openaichat.ChatRoleUser {
		text = req.Messages[n-1].Content
	}
	entries := in.notes
	if len(req.Messages) > 0 {
		// A turn a completion started has no message of the person's
		// (ADR-0358 §SD5): the note the first round writes is its input.
		user := agentrun.Entry{Kind: agentrun.KindUser, Role: projection.RoleUser, Body: text, Turn: req.Turn, Label: harnessLabel()}
		if sent != nil {
			user = *sent
		}
		entries = append(entries, user)
	}
	if _, err = coord.append(jctx, w, entries...); err != nil {
		return
	}
	// A turn that ends without an answer is not resent (ADR-0265 §SD3):
	// its entries are dropped from the projection, kept in the record.
	defer func() {
		state := "answered"
		switch {
		case err != nil:
			state = "failed"
		case out.stopped != "":
			state = "stopped"
		}
		if state != "answered" {
			if _, derr := coord.dropTurn(jctx, w, req.Turn); derr != nil && err == nil {
				err = derr
			}
			coord.untell(marks)
		}
		// The artefact as the turn leaves it, for a resume (ADR-0282 §SD7).
		coord.syncArtefactJournal(jctx, w, req.Turn, artefactFormTurn)
		// A screenshot shown this turn stays for this turn: the next turn
		// sends a placeholder in its place (ADR-0287 §SD5).
		if _, serr := coord.stripPixelsJournal(jctx, w); serr != nil && err == nil {
			err = serr
		}
		if _, terr := coord.append(jctx, w, agentrun.Entry{Kind: agentrun.KindTurn, Turn: req.Turn, TurnEnd: turnEnd(state, out.stopped), Label: harnessLabel()}); terr != nil && err == nil {
			err = terr
		}
		// A chain head per turn end, covering the turn's end (ADR-0314
		// §SD3).
		coord.shipHead(jctx, w, func(c anchor.Cadence) bool { return c.PerTurn })
	}()
	if err = coord.beginStopsTurn(jctx, w, req.Turn); err != nil {
		return
	}
	// stopped ends the turn on a stop's verdict (ADR-0370 §SD4):
	// the reason, and whether the conversation ends with it.
	stopped := func(v stopVerdict) {
		out.stopped = v.reason
		if v.action >= stopActionEnd {
			out.ended, out.endedWhy = v.action, v.reason
		}
	}
	parent := req.ParentCallId
	limit := coord.roundLimit()
	_, mode := seams.toolMode.Get()
	if m, ok := toolModeByName(coord.activeProfile().ToolMode); ok {
		mode = m
	}
	// cuts counts the calls in a row that gave the turn nothing to keep: cut
	// at their ceiling, or empty.
	cuts := 0
	// forced says the last round is being asked a second time, with the
	// tool choice named; it adds the one round that takes.
	forced := false
	for round := 0; round < limit; round++ {
		if progress != nil {
			progress(round, "")
		}
		// Before a request the stops see the round before it and what the
		// artefact has become (ADR-0370 §SD5).
		var sv stopVerdict
		if sv, err = coord.checkStops(ctx, jctx, w, req.Turn, round, stopPointRequest, false); err != nil {
			return
		}
		if sv.action >= stopActionStop {
			stopped(sv)
			return
		}
		// How long the turn has taken, when another step of it has passed
		// (chat_elapsed.go). Like the stops it sits beside the seams: a new
		// element would change every run's fingerprint.
		if err = coord.tellElapsed(jctx, w, req.Turn, round, limit); err != nil {
			return
		}
		rs := requestState{ctx: ctx, jctx: jctx, coord: coord, cli: cli, w: w, req: req, round: round, limit: limit, parent: parent, forced: forced}
		stood := coord.laneStandNow()
		seams.configure.Apply(&rs)
		if err = rs.err; err != nil {
			return
		}
		if round == 0 {
			// A turn on another lane than the last one migrates the
			// conversation (chat_migrate.go).
			if err = coord.settleMigration(jctx, w, req.Turn, stood); err != nil {
				return
			}
		}
		if rs.omitTo > 0 {
			out.omitTo = rs.omitTo
		}
		key := requestKey(req.Turn, round)
		reqLabel := coord.requestLabel(rs.batch)
		meta := &agentrun.RequestMeta{Digest: rs.digest, Messages: uint32(len(rs.msgs)), Tools: uint32(len(rs.req.Tools)), Round: uint32(round), Label: reqLabel.String()}
		if _, err = coord.journalRequest(jctx, w, &rs.req, agentrun.Entry{Key: key, Request: meta, Turn: req.Turn, Label: reqLabel}); err != nil {
			return
		}
		out.digest = rs.digest
		coord.setStage(stageModel)
		var res llm.Response
		// A call lost in transport is sent again, unchanged, in the same
		// round where retries are set for it (chat_transport.go).
		for lost := 0; ; lost++ {
			step := coord.steps.begin(turnStep{kind: stepModel, round: round})
			res, err = coord.pacedCall(ctx, func() (llm.Response, error) {
				return coord.complete(ctx, cli, w, rs.req, func(d llm.Delta) { coord.steps.grow(step, d) })
			})
			pace := coord.served.paceOf(rs.req.Route, res.Account)
			coord.steps.finish(step, func(s *turnStep) {
				s.content, s.reasoning, s.asking = clip(res.Content, stepContentMax), clipTail(res.Reasoning, stepReasoningMax), nil
				s.tools, s.inTokens, s.outTokens, s.failed = len(res.ToolCalls), res.InputTokens, res.OutputTokens, err != nil
				s.account = res.Account
				s.reread, s.changed = res.RereadTokens, res.ChangedTokens
				s.pace = pace
				s.circling = circles(res.Content) || (res.Content == "" && circles(res.Reasoning))
			})
			if err == nil || !retryTransport(ctx, err, lost, coord.conversation) {
				break
			}
		}
		if rs.lastRound != 0 {
			// The note was for this call only.
			if _, derr := coord.append(jctx, w, agentrun.Entry{Kind: agentrun.KindEdit, Target: rs.lastRound, Form: agentrun.FormDrop, Turn: req.Turn, Label: harnessLabel()}); derr != nil && err == nil {
				err = derr
				return
			}
		}
		if err != nil {
			// A call cut at its ceiling is asked again in the next round
			// where the profile has retries for it (chat_cut.go). Like the
			// notes of the turn's time it sits beside the seams.
			if tokens, cut := cutOff(err); cut {
				again, cerr := coord.retryCut(jctx, w, req.Turn, cutNote(tokens, false), cuts, round == limit-1)
				if cerr != nil {
					err = cerr
					return
				}
				if again {
					cuts, err = cuts+1, nil
					continue
				}
			}
			if _, rec, claimed := seams.recover.Decide(recoverState{err: err, activity: len(out.activity)}); claimed {
				out.stopped, out.stoppedErr, err = rec.stopped, err, nil
			}
			return
		}
		// So is one cut while it wrote text and called no tool: the text is
		// not kept, where it would have stood as the turn's answer.
		if tokens, cut := cutShort(res); cut {
			var again bool
			if again, err = coord.retryCut(jctx, w, req.Turn, cutNote(tokens, true), cuts, round == limit-1); err != nil {
				return
			}
			if again {
				cuts++
				continue
			}
		}
		// One that ended of itself with neither text nor a tool call is no
		// answer either: it is asked again, and past the limit it stops the
		// turn.
		if emptyReply(res) {
			var again bool
			if again, err = coord.retryCut(jctx, w, req.Turn, emptyNote(strings.TrimSpace(res.Reasoning) != ""), cuts, round == limit-1); err != nil {
				return
			}
			if !again {
				out.stopped = emptyStopped
				return
			}
			cuts++
			continue
		}
		// A last round that calls tools was told none can be called, in
		// words alone. Its reply is not kept, as a cut one is not, and the
		// round is asked once more without the choice.
		if rs.lastRound != 0 && !forced && len(res.ToolCalls) > 0 && len(rs.req.Tools) > 0 {
			forced = true
			limit++
			continue
		}
		cuts = 0
		parent = res.CallId
		out.final = res
		cs := callStatOf(round, res)
		out.calls = append(out.calls, cs)
		coord.noteAnswered(cs)
		if _, err = coord.append(jctx, w, agentrun.Entry{Kind: agentrun.KindReply, Key: key, Role: projection.RoleAssistant, Body: res.Content, Calls: projection.CallsBody(res.ToolCalls), Reasoning: res.Reasoning,
			Reply: replyMeta(res.CallId, res.FinishReason, res.InputTokens, res.OutputTokens), Turn: req.Turn, Label: coord.replyLabel(reqLabel), WriterRun: w.Run().Id, WriterTurn: req.Turn}); err != nil {
			return
		}
		sent := rs.msgs
		if rs.lastRound != 0 {
			// The note was for the call alone; what the turn keeps is the
			// rest.
			sent = sent[:len(sent)-1]
		}
		out.messages = append(slices.Clip(sent), openaichat.Message{Role: openaichat.ChatRoleAssistant, Content: res.Content, ToolCalls: res.ToolCalls})
		verdict, _, _ := seams.stop.Decide(stopState{toolCalls: len(res.ToolCalls), lastRound: round == limit-1})
		// After a reply the stops see it and the calls it asks for, before
		// any of them runs. An answer leaves nothing to hold or stop: there
		// only a stop that ends the conversation acts.
		if sv, err = coord.checkStops(ctx, jctx, w, req.Turn, round, stopPointReply, verdict == stopVerdictAnswered); err != nil {
			return
		}
		if verdict == stopVerdictAnswered {
			if sv.action >= stopActionEnd {
				out.ended, out.endedWhy = sv.action, sv.reason
			}
			break
		}
		if sv.action >= stopActionStop {
			stopped(sv)
			return
		}
		if verdict == stopVerdictStopped {
			rounds := limit
			if forced {
				// The second asking of the last round is not one of the
				// turn's rounds.
				rounds--
			}
			out.stopped, out.roundsOut = "the model kept calling tools past "+strconv.Itoa(rounds)+" rounds", true
			return
		}
		rs2 := roundState{ctx: ctx, jctx: jctx, coord: coord, w: w, turn: req.Turn, round: round, reply: res, progress: progress, out: out}
		mode.run(&rs2)
		if err = rs2.err; err != nil {
			return
		}
		limit = coord.extendRounds(limit)
	}
	return
}
