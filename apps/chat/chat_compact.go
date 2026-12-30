package chat

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/keelson/runtime/queryengine"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// Compaction (ADR-0316): the plan is the projection's reading of the
// journal (projection.PlanCompaction); the act, here, writes the compact
// entry — derived from the span alone when an elision brings the request
// under the trigger, from the summariser's answer when it does not; the
// apply pass is the fold's. A compaction rewrites the request from its
// summary message on, which costs a provider's cached prefix and, on a
// server that keeps the conversation's state, a second read of everything
// kept; so the plan cuts down to the profile's target, a share of the
// context below the trigger, and not just under the trigger. The
// summariser request extends the turn's on the turn's route (§SD3): the
// turn's messages and the turn's tools as the turn would send them, then
// the instruction as one more message, so a provider's cache, or a server
// holding the conversation, has read everything but the instruction. The
// tools are there for that alone: the instruction says to call none, a
// call the answer asks for is not made, and an answer of calls without
// text is a failed summary. Its answer is model output re-entering, labelled as the reply
// would be, and the person's messages ride beside it verbatim up to the
// pin budget (law L25). The constants are the profile's; the trigger is a share of the
// route's context, counted over what the request's fixed part leaves of
// it (projection.Trigger), re-checked for thrash against the route's real context
// when it is below the floor the profile was validated at. What the plan
// cannot do is recorded in the journal rather than worked around: a
// summariser that failed leaves no elision the plan judged too small
// (law L24), and a request no cut brings under the trigger goes out as it
// is: a provider that refuses it surfaces as the turn's failure.

const (
	// compactPurpose names the summariser call in the call record, under
	// the prompt book's `chat/<slug>` convention.
	compactPurpose = promptBookId + "/summariser"
	// compactNoteName names the journal's record of a compaction the plan
	// could not make: an ignorable entry, kept out of the projection.
	compactNoteName = "compaction"
	// recallBudget bounds what a recall returns.
	recallBudget = 64 << 10
)

// compactConstants are the run's profile's constants under this route:
// the trigger is the route's context times the profile's share; a route
// whose context is unknown never compacts, as its context bar never
// warns, and so does a coordinator with no run open. A route whose
// context is below the floor the profile was validated at takes the
// constants fitted to its trigger (projection.Constants.Fit) and is
// checked for thrash again with the head as projected; compaction is off
// for the conversation when even the fitted constants leave the head no
// room, and the meter says so (compactState).
// It also says whether the check turned compaction off just now, the one
// time the turn tells it as a step.
func (inst *coordinator) compactConstants(headTokens int64) (c projection.Constants, turnedOff bool, why string) {
	inst.mu.Lock()
	p, size, fixed := inst.profile, inst.route.context, inst.fixed
	inst.mu.Unlock()
	if size <= 0 || p.Id == "" {
		return
	}
	var err error
	if c, err = constantsUnder(p, size, fixed, headTokens); err != nil {
		why = "the head alone, " + strconv.FormatInt(headTokens, 10) + " tokens of system prompt and open windows, leaves no room to compact under a " + strconv.FormatInt(int64(size), 10) + "-token context"
		if _, logged := compactOff.LoadOrStore(inst.conversation, why); !logged {
			turnedOff = true
			log.Warn().Err(err).Str("conversation", inst.conversation).Int32("context", size).Int64("head", headTokens).Int64("floor", p.CompactContextFloor).Msg("chat: the route's context is below the profile's floor and the fitted constants would thrash under it; compaction is off for this conversation")
		}
		return projection.Constants{}, turnedOff, why
	}
	compactOff.Delete(inst.conversation)
	return
}

// constantsUnder are a profile's constants for a context of size tokens
// whose requests have a fixed part and a head of so many; err when they
// would thrash there.
func constantsUnder(p ProfileT, size int32, fixed int64, headTokens int64) (c projection.Constants, err error) {
	c = p.Compact
	c.TriggerTokens = triggerTokens(p, size, fixed)
	c.TargetTokens = int64(size) * int64(p.CompactTargetPercent) / 100
	if int64(size) < p.CompactContextFloor {
		c = c.Fit(c.TriggerTokens)
		err = c.Validate(headTokens)
	}
	return
}

// compactStep records a compaction's outcome as a step of the turn: what
// it did or why not, for the waiting bubble and the landed turn's details.
func (inst *coordinator) compactStep(round int, name string, why string, refused bool, failed bool) {
	i := inst.steps.begin(turnStep{kind: stepCompact, round: round, name: name, result: why, refused: refused, failed: failed})
	inst.steps.finish(i, func(*turnStep) {})
}

// setProjected is the request's size as re-projected after a compaction,
// what the context meter shows until the next answer reports its own;
// zero clears it.
func (inst *coordinator) setProjected(tokens int64) {
	inst.mu.Lock()
	inst.projected = tokens
	inst.mu.Unlock()
}

// projectedSize is the re-projected size after a compaction, zero once an
// answer has reported since.
func (inst *coordinator) projectedSize() (tokens int64) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.projected
}

// compactOff holds the conversations whose last request found compaction
// off by the thrash check, each with why, told once until it is on again.
var compactOff sync.Map

// triggerTokens is the profile's share of a route's context, counted over
// what the request's fixed part leaves of it (projection.Trigger); of the
// whole context while no request has sized the fixed part.
func triggerTokens(p ProfileT, size int32, fixed int64) int64 {
	return projection.Trigger(int64(size), p.CompactTriggerPercent, fixed, p.CompactReserveTokens)
}

// setFixed keeps the request's fixed part as the round's projection sized
// it, for the trigger the plan and the meter read.
func (inst *coordinator) setFixed(tokens int64) {
	inst.mu.Lock()
	inst.fixed, inst.fixedSized = tokens, true
	inst.mu.Unlock()
}

// compactState is what the context meter shows: the trigger the route's
// context gives, zero with no route context or no run open; off when the
// thrash check turned compaction off for the conversation at the last
// request, with why. The trigger stays while compaction is off, so the
// meter keeps turning where the person was told it would and the line
// above the composer can say what changed.
func (inst *coordinator) compactState() (trigger int64, off bool, why string) {
	inst.mu.Lock()
	p, size, fixed, sized, w := inst.profile, inst.route.context, inst.fixed, inst.fixedSized, inst.journal
	inst.mu.Unlock()
	if size <= 0 || p.Id == "" {
		return
	}
	if !sized && w != nil {
		// A run opened from the store and not asked anything yet: the
		// meter turns where the run's next request will compact.
		entries := w.Entries()
		reported, at := lastReported(entries)
		fixed = projection.Fixed(entries, sectionOrder(), reported, at)
		inst.setFixed(fixed)
	}
	trigger = triggerTokens(p, size, fixed)
	if v, ok := compactOff.Load(inst.conversation); ok {
		off, why = true, v.(string)
	}
	return
}

// headTokens is the size of the batch's head: what the thrash check is
// run against.
func headTokens(b projection.Batch) int64 {
	var head projection.Batch
	for _, m := range b.Messages {
		if m.Part == projection.PartHead {
			head.Messages = append(head.Messages, m)
		}
	}
	return projection.Tokens(head)
}

// configureCompaction is the "compact" element of the configure seam: it
// runs the plan over the journal after the round's projection and, when
// the plan says so, the act, then projects again.
func configureCompaction(s *requestState) {
	if s.err != nil {
		return
	}
	entries := s.w.Entries()
	reported, at := lastReported(entries)
	// The trigger is counted over the fixed part as this request has it.
	s.coord.setFixed(projection.Fixed(entries, sectionOrder(), reported, at))
	c, turnedOff, offWhy := s.coord.compactConstants(headTokens(s.batch))
	if turnedOff {
		s.coord.compactStep(s.round, "off for this conversation", offWhy, false, true)
	}
	if c.TriggerTokens <= 0 {
		return
	}
	plan := projection.PlanCompaction(entries, sectionOrder(), c, reported, at)
	switch plan.Verdict {
	case projection.VerdictNone:
		return
	case projection.VerdictRefuse:
		// No cut brings the request under the trigger, neither at a turn
		// start nor at a round outside the kept ones: the request goes out
		// as it is, and the journal says so once a turn.
		if !compactNoted(entries, s.req.Turn, compactNoteRefused) {
			why := "the request is " + strconv.FormatInt(plan.Estimated, 10) + " tokens, over the trigger of " + strconv.FormatInt(c.TriggerTokens, 10) +
				", and no cut brings it under, at a turn start or at a round outside the latest " + strconv.Itoa(c.KeepRounds)
			log.Warn().Str("conversation", s.coord.conversation).Int64("estimated", plan.Estimated).Int64("trigger", c.TriggerTokens).Msg("chat: the request is over the trigger and no cut fits")
			s.coord.compactStep(s.round, "refused", why, true, false)
			s.err = s.coord.noteCompaction(s.jctx, s.w, s.req.Turn, compactNoteRefused, why)
		}
		return
	case projection.VerdictSummarise:
		if compactNoted(entries, s.req.Turn, compactNoteFailed) {
			// The summariser failed this turn already; it is not asked
			// again until the next.
			return
		}
	}
	if s.err = s.coord.compact(s, plan, c); s.err != nil {
		return
	}
	// The tool set grew by recall; declare it, then project again.
	tools := s.coord.tools(s.ctx)
	if s.err = s.coord.syncTools(s.jctx, s.w, tools); s.err != nil {
		return
	}
	if s.batch, s.msgs, s.digest, s.err = s.coord.project(s.jctx, s.w); s.err != nil {
		return
	}
	s.req.Messages, s.req.Tools = s.msgs, tools
	tier := s.coord.requestLabel(s.batch).Tier
	s.req.Tier = uint8(tier)
	s.coord.mu.Lock()
	s.coord.curTier = tier
	s.coord.mu.Unlock()
	// The meter shows the request as it goes out now, not the size the
	// last answer reported before the cut: sized as the plan sized it,
	// on top of that report.
	s.coord.setProjected(projection.Size(s.w.Entries(), sectionOrder(), reported, at))
}

// The forms of the journal's records of a compaction not made.
const (
	compactNoteRefused = "refused"
	compactNoteFailed  = "summariser-failed"
)

// compactNoted says the turn carries a record of the form already.
func compactNoted(entries []agentrun.Entry, turn string, form string) bool {
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Kind == agentrun.KindIgnorable && e.Name == compactNoteName && e.Form == form && e.Turn == turn {
			return true
		}
	}
	return false
}

// noteCompaction records in the journal, outside the projection, that a
// compaction was not made and why: the request went out over the trigger
// (law L24 does not hold for it).
func (inst *coordinator) noteCompaction(ctx context.Context, w *agentrun.Writer, turn string, form string, why string) (err error) {
	_, err = inst.append(ctx, w, agentrun.Entry{Kind: agentrun.KindIgnorable, Name: compactNoteName, Form: form, Body: why, Turn: turn, Label: harnessLabel()})
	return
}

// lastReported is the provider's prompt tokens for the last answered
// request and the ordinal of its reply, zero where none reported any.
func lastReported(entries []agentrun.Entry) (tokens int64, at uint32) {
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Kind != agentrun.KindReply {
			continue
		}
		if e.Reply != nil && e.Reply.InputTokens > 0 {
			return int64(e.Reply.InputTokens), e.Ordinal
		}
		return
	}
	return
}

// compact is the act: the compact entry, after the summariser's intent,
// request and outcome when the plan says to summarise. The summariser
// reads the request the round projected, so its call carries that
// request's label (laws L3 and L6): the intent and the request entry
// carry it, the outcome and the compact entry the reply's over it. A
// summariser that fails leaves the journal as it was but for the intent,
// the request, the outcome recording the failure, and the record that the
// turn went out over the trigger: the elision the plan judged too small is
// not written in its place, and the summariser is not asked again this
// turn. A request that would not fit the lane's context is asked in parts
// (summariseInParts). After a cut the snapshots the model was told before
// it — the settings' ceiling, the artefact's state — are told again, since
// the cut took them; the notices — the changes others made, the pixels — are not
// composed again, since composing them is what takes them (ADR-0269
// §SD8).
func (inst *coordinator) compact(s *requestState, plan projection.Plan, c projection.Constants) (err error) {
	ctx, jctx, cli, w, req, msgs := s.ctx, s.jctx, s.cli, s.w, s.req, s.msgs
	entry := agentrun.Entry{Kind: agentrun.KindCompact, Run: w.Run().Id, Target: plan.Cut, From: plan.From, Turn: req.Turn, Form: projection.FormElide, Body: plan.Elided, Label: plan.Label}
	if plan.Verdict == projection.VerdictSummarise {
		if cli == nil {
			inst.compactStep(s.round, "failed", "no model to summarise with", false, true)
			return inst.noteCompaction(jctx, w, req.Turn, compactNoteFailed, "no model to summarise with")
		}
		key := "compact#" + strconv.FormatUint(uint64(plan.Cut), 10)
		rl := inst.requestLabel(s.batch)
		sreq := req
		// The tools stay as the turn has them (see the package's note on
		// compaction); the choice is left to the model, since naming
		// "none" is what some servers render by leaving the tools out.
		sreq.Purpose, sreq.ToolChoice = compactPurpose, ""
		lc, lerr := inst.turnLane(lanePurposeSummariser, rl, sreq.Sensitivity == queryengine.SensitivityConfined)
		if lerr != nil {
			inst.compactStep(s.round, "failed", lerr.Error(), false, true)
			return inst.noteCompaction(jctx, w, req.Turn, compactNoteFailed, lerr.Error())
		}
		sreq.Route = lc.lane
		size := inst.routeContext()
		budget := summaryBudgetOf(c, inst.summaryReasoning(lc.lane), size)
		instruction := summariserInstruction(plan.CutText, len(sreq.Tools) > 0, budget)
		step := inst.steps.begin(turnStep{kind: stepCompact, round: s.round, name: "summarising"})
		var res llm.Response
		var cerr error
		whole, fits := wholeBudget(plan, instruction, budget, size)
		if fits {
			budget = whole
		}
		sreq.MaxTokens, sreq.Extra = budget.ceiling(), budget.extra(sreq.Extra)
		if fits {
			sreq.Messages = append(slices.Clip(msgs), openaichat.Message{Role: openaichat.ChatRoleUser, Content: instruction})
			res, cerr, err = inst.askSummary(s, sreq, plan, key, s.digest, rl, servedSummary)
		} else {
			res, cerr, err = inst.summariseInParts(s, plan, c, budget, sreq, key, rl, size, step)
		}
		if err != nil {
			inst.steps.finish(step, func(st *turnStep) {
				st.name, st.result, st.failed = "failed", "the summary could not be recorded: "+err.Error(), true
			})
			return
		}
		if cerr != nil {
			log.Warn().Err(cerr).Str("conversation", inst.conversation).Msg("chat: the summariser failed; the request goes out over the trigger this turn")
			inst.steps.finish(step, func(st *turnStep) {
				st.name, st.result, st.failed = "failed", "the summariser failed: "+cerr.Error()+"; the request stays over the trigger", true
			})
			return inst.noteCompaction(jctx, w, req.Turn, compactNoteFailed, "the summariser failed: "+cerr.Error()+"; the request stays over the trigger")
		}
		inst.steps.finish(step, func(st *turnStep) {
			st.name, st.inTokens, st.outTokens = "summarised", res.InputTokens, res.OutputTokens
			st.result = compactWhat(plan)
		})
		entry.Form, entry.Key = projection.FormSummary, res.CallId
		entry.Body = res.Content + projection.PersonVerbatim(plan.Person, c.PinBytes)
		entry.Label = plan.Label.Join(inst.replyLabel(rl))
		entry.WriterRun, entry.WriterTurn = w.Run().Id, req.Turn
	}
	if _, err = inst.append(jctx, w, entry); err != nil {
		return
	}
	if plan.Verdict != projection.VerdictSummarise {
		inst.compactStep(s.round, "elided", compactWhat(plan), false, false)
	}
	inst.mu.Lock()
	inst.compacted = true
	inst.cuts++
	// The snapshots are news again: the cut took the notes that carried them.
	inst.toldOnce, inst.artToldN = false, false
	inst.appsTold, inst.deskTold = "", ""
	inst.mu.Unlock()
	for _, src := range contextSources {
		if src.form != contextFormSnapshot {
			continue
		}
		text := src.compose(ctx, inst, req.Turn)
		if text == "" {
			continue
		}
		if _, err = inst.append(jctx, w, agentrun.Entry{Kind: agentrun.KindNote, Name: src.name, Form: src.form.String(), Body: text, Turn: req.Turn, Label: harnessLabel()}); err != nil {
			return
		}
	}
	return
}

// askSummary is one call of the summariser: its intent and request entry,
// the call, its outcome. digest is the projection the request extends,
// empty for one that is no projection. cerr is a call that gave no summary,
// recorded in its outcome; err a journal that refused a write. A part's
// outcome (who) keeps the answer, which no compact entry will.
func (inst *coordinator) askSummary(s *requestState, sreq llm.Request, plan projection.Plan, key string, digest string, rl agentrun.Label, who servedWhoE) (res llm.Response, cerr error, err error) {
	w, turn := s.w, s.req.Turn
	request := &agentrun.RequestMeta{Digest: digest, Messages: uint32(len(sreq.Messages)), Round: uint32(s.round), Label: rl.String()}
	intent := &agentrun.CompactIntent{Cut: plan.Cut, From: plan.From, Span: uint32(len(plan.Span))}
	if _, err = inst.journalRequest(s.jctx, w, &sreq, agentrun.Entry{Key: key, Request: request, Turn: turn, Label: rl},
		agentrun.Entry{Kind: agentrun.KindIntent, Key: key, Name: "summarise", Effect: agentrun.EffectNone, Compact: intent, Turn: turn, Label: rl}); err != nil {
		return
	}
	res, cerr = inst.pacedCall(s.ctx, func() (llm.Response, error) { return s.cli.Complete(s.ctx, sreq) })
	if cerr == nil {
		name := inst.conversation
		if sreq.SideCall != "" {
			name += "/" + sreq.SideCall
		}
		inst.served.note(who, name, sreq.Route, res)
	}
	outcome := agentrun.Entry{Kind: agentrun.KindOutcome, Key: key, Name: res.CallId, Turn: turn, Label: inst.replyLabel(rl), WriterRun: w.Run().Id, WriterTurn: turn}
	if cerr == nil {
		switch {
		case strings.TrimSpace(res.Content) == "" && len(res.ToolCalls) > 0:
			cerr = errSummaryOfCalls
		case strings.TrimSpace(res.Content) == "":
			cerr = errSummaryWithoutText
		case res.Incomplete:
			// Its end is where the open work stands, and nothing in the
			// text would say that it is missing.
			cerr = errSummaryCut
		}
	}
	if cerr != nil {
		outcome.Body = "error: " + cerr.Error()
	} else {
		outcome.Reply = replyMeta(res.CallId, res.FinishReason, res.InputTokens, res.OutputTokens)
		if who == servedSummaryPart {
			outcome.Body = res.Content
		}
	}
	_, err = inst.append(s.jctx, w, outcome)
	return
}

// routeContext is the context size of the lane the turn runs on, 0 for
// unknown.
func (inst *coordinator) routeContext() int32 {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.route.context
}

// The summariser's answers that are no summary. None is asked again:
// like any failed summary it is recorded, and the request goes out over
// the trigger this turn.
var (
	errSummaryWithoutText = errors.New("it answered without text")
	errSummaryOfCalls     = errors.New("it called a tool instead of answering")
	errSummaryCut         = errors.New("its answer was cut off before the summary was finished")
)

// summariserInstruction is the message the summariser request ends in: the
// book's note, where the span ends, and, for a request that carries the
// turn's tools, that none is to be called. The length and that last
// sentence are composed here, beside the other per-call words, and not in the
// book: the length is the call's, and the sentence is said only to a request
// with tools.
func summariserInstruction(cutText string, tools bool, budget summaryBudget) (s string) {
	s = summariserNote + "\n\nSummarise everything before the person's message that begins: " + strconv.Quote(clip(cutText, 120)) + "\n\n" + budget.lengthNote()
	if tools {
		s += "\n\nThe tools above are listed for this request as for every other of the conversation, but none is run for it: call no tool, and answer in text."
	}
	return
}

// recall is the read-only act that brings an elided tool result back from
// the journal by its ordinal (ADR-0316 §SD2); the result re-enters under
// the label the journal holds it at, joined with the coordinator's, and
// marked with its writer when a model wrote it.
func (inst *coordinator) recall(call *callFrame, spec *toolSpec, args map[string]any) (content string, activity string) {
	w := inst.journalNow()
	n, ok := args["ordinal"].(float64)
	if w == nil || !ok || math.IsNaN(n) || math.IsInf(n, 0) || n < 1 || n != math.Trunc(n) || n > math.MaxUint32 {
		return "error: ordinal names a stub's ordinal", "recall: no ordinal"
	}
	ordinal := uint32(n)
	for _, e := range w.Entries() {
		if e.Ordinal != ordinal {
			continue
		}
		if e.Kind != agentrun.KindOutcome || e.Role != projection.RoleTool {
			return "error: ordinal " + strconv.FormatUint(uint64(ordinal), 10) + " is not a tool result", "recall: not a result"
		}
		content = e.Body
		if spec.budget > 0 && len(content) > spec.budget {
			content = cutRunes(content, spec.budget) + "\n… cut at " + strconv.Itoa(spec.budget) + " bytes"
		}
		if e.Label.Level >= agentrun.LevelExternal {
			inst.markTainted(call)
		}
		call.noteWriter(writerRef{run: e.WriterRun, turn: e.WriterTurn, ordinal: e.WriterOrdinal, label: e.Label})
		return content, "recalled the result at ordinal " + strconv.FormatUint(uint64(ordinal), 10)
	}
	return "error: no entry at ordinal " + strconv.FormatUint(uint64(ordinal), 10), "recall: no such ordinal"
}

// cutRunes is s cut to at most n bytes on a rune boundary.
func cutRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// compactWhat is a made compaction's line: where it cut and what it
// brought the request from and to, as the plan estimated.
func compactWhat(plan projection.Plan) string {
	where := "cut at ordinal "
	if plan.Pinned != 0 {
		// A cut on a round keeps the person's message (ADR-0316 Update
		// 2026-11-16).
		where = "cut inside the turn, keeping your message, at ordinal "
	}
	return where + strconv.FormatUint(uint64(plan.Cut), 10) + ", from " + strconv.FormatUint(uint64(plan.From), 10) +
		": about " + strconv.FormatInt(plan.Estimated, 10) + " tokens to about " + strconv.FormatInt(plan.After, 10)
}
