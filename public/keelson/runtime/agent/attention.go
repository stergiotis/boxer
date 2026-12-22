package agent

import (
	"iter"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// The dispatcher as a source of the person's queue (ADR-0324): its
// grant requests, widenings, confirmations and moderators' questions are
// items there, decided in host cards rather than modals. The dispatcher keeps
// their state; the queue reads it each frame.

// Item keys: the source prefix, the item's kind, its own key.
const (
	cardPrefix        = "agent/"
	cardRequest       = cardPrefix + "req/"
	cardConfirmation  = cardPrefix + "confirm/"
	cardSuggestions   = cardPrefix + "suggest/"
	cardModeratorAsks = cardPrefix + "moderator/"
)

var _ attention.SourceI = (*Service)(nil)

// shownCard is what an open card drew: one of a request with its windows, a
// confirmation, a task's suggestions in one window, those already answered
// included, or a moderator's question.
type shownCard struct {
	request     *request
	windows     []windowRow
	proposal    *proposalRef
	suggestions []proposalRef
	question    *question
	// answered is whether the person answered in the card, problem why an
	// accepted confirmation was not carried out.
	answered bool
	problem  string
	// told is how many of suggestions, from the first, are of a round before:
	// kept for their result only.
	told int
}

// confirmationKey is the queue's key of a consequential command's
// confirmation.
func confirmationKey(p proposalRef) string {
	return cardConfirmation + p.t.id + "/" + p.rec.key
}

// suggestionsKey is the queue's key of what task t suggests in window: one
// item, however many changes (ADR-0431 §SD7).
func suggestionsKey(t *task, window uint64) string {
	return cardSuggestions + t.id + "/" + strconv.FormatUint(window, 10)
}

// suggestionsOf is the pending suggestions behind an item key, oldest first.
// The caller holds mu.
func (inst *Service) suggestionsOf(key string) (out []proposalRef) {
	for _, p := range inst.proposals(0, false) {
		if suggestionsKey(p.t, p.rec.instance) == key {
			out = append(out, p)
		}
	}
	return
}

func (inst *Chrome) remember(key string, s shownCard) {
	if inst.shown == nil {
		inst.shown = make(map[string]shownCard, 4)
	}
	inst.shown[key] = s
}

// WaitingItems lists what the person owes the dispatcher, expiring stale
// requests.
func (inst *Service) WaitingItems() iter.Seq[attention.Item] {
	return func(yield func(attention.Item) bool) {
		items := make([]attention.Item, 0, 4)
		names := inst.windowNames()
		inst.mu.Lock()
		timeout := inst.requestTimeout()
		for _, r := range inst.pending() {
			kind := attention.KindGrantRequest
			conv := r.conversation
			bound, why := r.created.Add(timeout), "expires"
			if r.task != nil || r.held != nil {
				kind = attention.KindWidening
			}
			if r.task != nil {
				if conv == "" {
					conv = r.task.conversation
				}
				if !r.task.deadline.IsZero() && r.task.deadline.Before(bound) && (r.held == nil || r.held.need != needDeadline) {
					bound, why = r.task.deadline, "expires with its task"
				}
			}
			items = append(items, attention.Item{Key: cardRequest + r.key, Kind: kind, App: r.actor, Instance: r.actorInstance,
				Conversation: conv, Summary: inst.requestSummary(r, names), Created: r.created, Bound: bound, BoundWhy: why})
		}
		itemOf := func(p proposalRef, key string, kind string, eff app.OperationEffectE, summary string) (it attention.Item) {
			it = attention.Item{Key: key, Kind: kind, Effect: eff, App: p.t.actor, Instance: p.t.actorInstance,
				Conversation: p.t.conversation, Summary: summary, Created: p.rec.created}
			if !p.t.deadline.IsZero() {
				it.Bound, it.BoundWhy = p.t.deadline, "expires with its task"
			}
			return
		}
		for _, p := range inst.proposals(0, true) {
			items = append(items, itemOf(p, confirmationKey(p), attention.KindConfirmation, app.OperationEffectConsequential,
				names.asker(inst.display(p.t.actor), p.t.actor, p.t.actorInstance)+" asks to "+p.rec.spec.Summary+" in "+names.window(p.rec.instance)))
		}
		for w := range inst.forms {
			if _, open := names.titles[w]; !open {
				delete(inst.forms, w)
			}
		}
		suggested := make(map[string][]proposalRef, 2)
		suggestions := inst.proposals(0, false)
		newest := make(map[string]time.Time, 2)
		for _, p := range suggestions {
			key := suggestionsKey(p.t, p.rec.instance)
			suggested[key] = append(suggested[key], p)
			newest[key] = p.rec.created // oldest first
		}
		for _, p := range suggestions {
			// One item per task and window, as old as its oldest change.
			key := suggestionsKey(p.t, p.rec.instance)
			mine := suggested[key]
			if len(mine) == 0 {
				continue
			}
			delete(suggested, key)
			it := itemOf(p, key, attention.KindSuggestion, app.OperationEffectUnspecified,
				suggestionsHeadline(inst.display(p.t.actor), p, len(mine), names))
			it.Updated = newest[key]
			if inst.drawnInWindow(mine, p.rec.instance, names) {
				it.FormIn = p.rec.instance
			}
			items = append(items, it)
		}
		inst.mu.Unlock()
		m := &inst.moderation
		m.mu.Lock()
		for _, q := range m.questions {
			items = append(items, attention.Item{Key: cardModeratorAsks + q.key, Kind: attention.KindModeratorQuestion,
				App: q.moderator, Summary: inst.display(q.moderator) + " asks: " + clip(q.text, 80), Created: q.created})
		}
		m.mu.Unlock()
		for _, it := range items {
			if !yield(it) {
				return
			}
		}
	}
}

// requestSummary is the queue's one line for r: host-written, never the
// model's words. The caller holds mu.
func (inst *Service) requestSummary(r *request, names windowNames) (s string) {
	who := names.asker(inst.display(r.actor), r.actor, r.actorInstance)
	switch {
	case r.held != nil:
		return who + " asks to call " + r.held.req.Operation + " in " + names.window(r.held.req.Instance)
	case r.task != nil:
		return who + " asks for more in the task it holds"
	default:
		return who + " asks to start a task"
	}
}

// suggestionsHeadline says who suggests how many changes where.
func suggestionsHeadline(display string, p proposalRef, n int, names windowNames) string {
	return names.asker(display, p.t.actor, p.t.actorInstance) + " suggests " + changes(n) + " in " + names.window(p.rec.instance)
}

// changes counts suggested changes in words.
func changes(n int) string {
	if n == 1 {
		return "1 change"
	}
	return strconv.Itoa(n) + " changes"
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// admit counts one item the person is asked for against the flood limit
// (ADR-0324 §SD6); reason is the refusal the asking model reads. The
// stream is the conversation, else the asking window.
func (inst *Service) admit(actor app.AppIdT, instance uint64, conversation string) (ok bool, reason string) {
	if inst.cfg.Attention == nil {
		return true, ""
	}
	stream := conversation
	if stream == "" {
		stream = string(actor) + "#" + strconv.FormatUint(instance, 10)
	}
	return inst.cfg.Attention.Flood.Admit(stream, time.Now())
}

// admitProposal counts a proposal against the flood limit; on a refusal it
// takes the proposal back and returns the reason. A confirmation counts each
// time. What a task suggests in one window is one item, which grows and
// shrinks, so it counts once per FloodWindow (ADR-0431 §SD7). The caller holds
// mu.
func (inst *Service) admitProposal(t *task, rec *callRec) (refused string) {
	if rec.proposal == nil {
		return ""
	}
	now := time.Now()
	if last, counted := t.suggestedIn[rec.instance]; !rec.proposal.confirm && counted && now.Sub(last) < attention.FloodWindow {
		return ""
	}
	if ok, why := inst.admit(t.actor, t.actorInstance, t.conversation); !ok {
		rec.proposal = nil
		return why
	}
	if !rec.proposal.confirm {
		if t.suggestedIn == nil {
			t.suggestedIn = make(map[uint64]time.Time, 1)
		}
		t.suggestedIn[rec.instance] = now
	}
	return ""
}

// RenderCard draws the body of the card for item key, a key this source
// reported, and says whether the person decided the item in it. The caller is the render
// goroutine.
func (inst *Chrome) RenderCard(key string, ids *c.WidgetIdStack) (decided bool) {
	if strings.HasPrefix(key, cardSuggestions) {
		inst.renderSuggestions(key, ids)
		return false
	}
	return inst.renderDecisionCard(key, ids)
}

// suggestionsHeight bounds a card's list of suggested changes; past it the
// list scrolls.
const suggestionsHeight float32 = 420

// renderSuggestions draws the changes a task suggests in one window, each with
// its own answer (ADR-0431 §SD7). An answered one keeps its place and says how
// it turned out, so nothing moves under the pointer. One runs at a time, since
// the next may build on it. The card ends by CardOutcome, never here.
func (inst *Chrome) renderSuggestions(key string, ids *c.WidgetIdStack) {
	svc := inst.svc
	shown := inst.shown[key]
	svc.mu.Lock()
	shown.join(svc.suggestionsOf(key))
	list := shown.suggestions
	results := make([]suggestionResult, len(list))
	waiting, running := 0, false
	for i, p := range list {
		svc.poll(p.t, p.rec)
		results[i] = resultOf(p.rec)
		switch {
		case results[i].pending:
			waiting++
		case results[i].running:
			running = true
		}
	}
	svc.mu.Unlock()
	inst.remember(key, shown)
	if len(list) == 0 {
		c.Label("These suggestions no longer wait.").Send()
		return
	}
	// Who and where once, for all of them.
	for rt := range c.RichTextLabel(suggestionsHeadline(svc.display(list[0].t.actor), list[0], len(list), svc.windowNames()) + ".") {
		rt.Strong()
	}
	c.Label("Accepting one runs it in the window. " + strconv.Itoa(waiting) + " of " + strconv.Itoa(len(list)) + " still to answer.").Wrap().Send()
	c.Separator().Send()
	if running {
		// No input tells the frame that the window applied it.
		c.RequestRepaintAfter(0.05)
	}
	bounded(ids.PrepareStr("agent-suggestions-"+key), suggestionsHeight, func() {
		for i, p := range list {
			if i > 0 {
				c.Separator().Send()
			}
			if !results[i].pending {
				inst.renderAnswered(p, results[i], ids)
				continue
			}
			accept, reject := false, false
			for range c.EnabledUi(!running).KeepIter() {
				accept, reject = inst.renderConfirmationBody(p, 1, true, ids)
			}
			switch {
			case running:
				continue
			case accept:
				// What kept it from running is in its row by the next frame.
				_ = svc.accept(p)
			case reject:
				svc.rejectProposal(p)
			default:
				continue
			}
			// The rows after it were drawn from before this answer.
			running, shown.answered = true, true
			inst.remember(key, shown)
			c.RequestRepaintAfter(0.05)
		}
	})
}

// join adds what waits now to the suggestions the card shows. When none of
// those shown waited any more, the task suggests again: the card keeps those
// that were not applied, whose result the person may not have read, and they
// no longer count towards how the card ends. The caller holds the service's mu.
func (inst *shownCard) join(waiting []proposalRef) {
	fresh := slices.DeleteFunc(slices.Clone(waiting), func(p proposalRef) bool {
		return slices.ContainsFunc(inst.suggestions, func(x proposalRef) bool { return x.rec == p.rec })
	})
	if len(fresh) == 0 {
		return
	}
	settled := func(p proposalRef) bool { r := resultOf(p.rec); return !r.pending && !r.running }
	round := inst.suggestions[inst.told:]
	if len(round) > 0 && !slices.ContainsFunc(round, func(p proposalRef) bool { return !settled(p) }) {
		inst.suggestions = slices.DeleteFunc(slices.Clone(round), func(p proposalRef) bool { return !resultOf(p.rec).failed })
		inst.told, inst.answered = len(inst.suggestions), false
	}
	inst.suggestions = append(inst.suggestions, fresh...)
}

// suggestionResult is how a suggested change stands, in the person's words.
type suggestionResult struct {
	pending bool
	running bool
	// text is what its row says once answered; failed that an accepted one
	// was not applied.
	text   string
	failed bool
}

// resultOf reads rec. The caller holds mu.
func resultOf(rec *callRec) (r suggestionResult) {
	out := rec.outcome
	taken := rec.proposal != nil && rec.proposal.taken
	switch {
	case out.Phase == opwire.PhaseProposed && !taken:
		r.pending = true
	case out.Phase.Result() == opwire.ResultDone:
		r.text = "Accepted and applied."
	case out.Phase == opwire.PhaseStale, out.Phase == opwire.PhaseConflict:
		r.failed, r.text = true, "Not applied: "+staleWhy+"."
	case out.Phase == opwire.PhaseRejected:
		r.text = "Rejected."
	case out.Phase.Final() && taken:
		r.failed, r.text = true, "Not applied: "+out.Reason+"."
	case out.Phase.Final():
		r.text = "Taken back before you answered."
	default:
		r.running, r.text = true, "Accepted; being applied."
	}
	return
}

// renderAnswered draws a suggested change that was answered as it was asked,
// with its result in the place of its buttons.
func (inst *Chrome) renderAnswered(p proposalRef, r suggestionResult, ids *c.WidgetIdStack) {
	for rt := range c.RichTextLabel(sentence(p.rec.spec.Summary)) {
		rt.Weak()
	}
	renderArguments(p.rec, ids)
	for rt := range c.RichTextLabel(r.text) {
		rt.Strong()
	}
	renderReason(p.rec, ids)
}

var _ attentionCardOutcomeI = (*Chrome)(nil)

// attentionCardOutcomeI is attentionchrome.CardOutcomeI, which this package
// does not import.
type attentionCardOutcomeI interface {
	CardOutcome(key string) (o attention.CardOutcome)
}

// CardOutcome is how the answers given in key's card turned out: its card
// stays while one runs, and when one was not applied.
func (inst *Chrome) CardOutcome(key string) (o attention.CardOutcome) {
	shown := inst.shown[key]
	o.Answered = shown.answered
	if shown.problem != "" {
		o.Problem = shown.problem
		return
	}
	if !shown.answered {
		return
	}
	svc := inst.svc
	svc.mu.Lock()
	defer svc.mu.Unlock()
	for _, p := range shown.suggestions[shown.told:] {
		svc.poll(p.t, p.rec)
		r := resultOf(p.rec)
		o.Running = o.Running || r.running
		if r.failed {
			if o.Problem != "" {
				o.Problem += "\n"
			}
			o.Problem += sentence(p.rec.spec.Summary) + " " + r.text
		}
	}
	return
}

func (inst *Chrome) renderDecisionCard(key string, ids *c.WidgetIdStack) (decided bool) {
	svc := inst.svc
	switch {
	case strings.HasPrefix(key, cardRequest):
		return inst.renderRequestCard(key, ids)
	case strings.HasPrefix(key, cardConfirmation):
		rest := strings.TrimPrefix(key, cardConfirmation)
		taskId, recKey, _ := strings.Cut(rest, "/")
		svc.mu.Lock()
		var found *proposalRef
		for _, p := range svc.proposals(0, true) {
			if p.t.id == taskId && p.rec.key == recKey {
				found = &p
				break
			}
		}
		svc.mu.Unlock()
		if found == nil {
			if found = inst.shown[key].proposal; found == nil {
				c.Label("This proposal is no longer waiting.").Send()
				return true
			}
		} else {
			kept := inst.shown[key]
			kept.proposal = found
			inst.remember(key, kept)
		}
		confirm, decline := inst.renderConfirmationBody(*found, 1, false, ids)
		switch {
		case confirm:
			if why := svc.accept(*found); why != "" {
				inst.remember(key, shownCard{proposal: found, answered: true,
					problem: sentence(found.rec.spec.Summary) + " Not carried out: " + why + ". Whoever asked was told."})
				return false
			}
		case decline:
			svc.rejectProposal(*found)
		}
		return confirm || decline
	case strings.HasPrefix(key, cardModeratorAsks):
		qKey := strings.TrimPrefix(key, cardModeratorAsks)
		m := &svc.moderation
		m.mu.Lock()
		var q *question
		for _, x := range m.questions {
			if x.key == qKey {
				q = x
			}
		}
		m.mu.Unlock()
		if q == nil {
			if q = inst.shown[key].question; q == nil {
				c.Label("This question is no longer waiting.").Send()
				return true
			}
		} else {
			inst.remember(key, shownCard{question: q})
		}
		allow, decline := inst.renderQuestionBody(q, 1, ids)
		switch {
		case allow:
			svc.answer(q, true)
		case decline:
			svc.answer(q, false)
		}
		return allow || decline
	}
	return true
}

// renderRequestCard draws a request as a card. The windows it offers are
// fixed when the card first draws: a request is decided on what it showed
// (ADR-0324 §SD2), so a listed window that closes disables Approve.
func (inst *Chrome) renderRequestCard(key string, ids *c.WidgetIdStack) (decided bool) {
	svc := inst.svc
	svc.mu.Lock()
	r := svc.requests[strings.TrimPrefix(key, cardRequest)]
	if r != nil {
		svc.expireRequest(r)
	}
	if r == nil || r.state != reqStatePending {
		svc.mu.Unlock()
		if s := inst.shown[key]; s.request != nil {
			inst.renderRequest(s.request, s.windows, 1, "", ids)
			return false
		}
		c.Label("This request is no longer waiting.").Send()
		return true
	}
	if r.cardWindows == nil {
		r.cardWindows = make([]windowRow, 0, 8)
		names := svc.windowNames()
		if svc.cfg.Host != nil {
			for _, info := range svc.cfg.Host.OpsInstances() {
				if info.Key != r.actorInstance {
					r.cardWindows = append(r.cardWindows, windowRow{key: info.Key, name: names.window(info.Key)})
				}
			}
		}
	}
	windows := r.cardWindows
	svc.mu.Unlock()
	inst.remember(key, shownCard{request: r, windows: windows})
	stale := ""
	if svc.cfg.Host != nil {
		live := make(map[uint64]bool, len(windows))
		for _, info := range svc.cfg.Host.OpsInstances() {
			live[info.Key] = true
		}
		for _, w := range windows {
			if !live[w.key] {
				stale = "A window this request lists has closed since the card opened. Close the card and open it again to decide on what is open now."
				break
			}
		}
	}
	// A stale card's Approve is drawn disabled, with the reason beside it.
	approve, decline := inst.renderRequest(r, windows, 1, stale, ids)
	if stale != "" {
		approve = false
	}
	if !approve && !decline {
		return false
	}
	svc.mu.Lock()
	var route *held
	if approve {
		route = svc.approve(r)
	} else {
		svc.reject(r)
	}
	svc.mu.Unlock()
	if route != nil {
		svc.routeHeld(route)
	}
	return true
}

// ForgetCard drops what a card fixed when it opened, so it shows the
// current state when opened again.
func (inst *Chrome) ForgetCard(key string) {
	delete(inst.shown, key)
	if !strings.HasPrefix(key, cardRequest) {
		return
	}
	svc := inst.svc
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if r := svc.requests[strings.TrimPrefix(key, cardRequest)]; r != nil {
		r.cardWindows = nil
	}
}

// OwnsCard reports whether key is one of this source's items.
func (inst *Chrome) OwnsCard(key string) bool { return strings.HasPrefix(key, cardPrefix) }
