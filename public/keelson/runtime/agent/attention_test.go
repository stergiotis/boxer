package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
)

// queueRig is a coordinator rig with an attention service whose flood limit
// admits perStream items per stream (ADR-0324).
func queueRig(t *testing.T, perStream int) (*rig, *attention.Service) {
	att := &attention.Service{Levels: &attention.Levels{}, Flood: attention.NewFlood(perStream, 0)}
	att.Queue = attention.NewQueue(att.Levels, 0)
	r := newRigWith(t, func(cfg *Config) {
		cfg.Coordinators = []string{"test.coordinator"}
		cfg.Attention = att
	})
	att.Queue.AddSource(r.svc)
	return r, att
}

func waitingKinds(att *attention.Service) (kinds []string) {
	open, _ := att.Queue.Snapshot(time.Now())
	for _, e := range open {
		kinds = append(kinds, e.Kind)
	}
	return
}

func TestRequestsAreQueueItemsNotModals(t *testing.T) {
	r, att := queueRig(t, 0)
	_, _, err := r.cli.RequestKey(context.Background(), GrantRequest{Plan: "tidy", Entries: []GrantEntry{{Instance: 7, Mode: ModeAct}}})
	require.NoError(t, err)
	open, _ := att.Queue.Snapshot(time.Now())
	require.Len(t, open, 1)
	e := open[0]
	assert.Equal(t, attention.KindGrantRequest, e.Kind)
	assert.Equal(t, attention.LevelYourTurn, e.Level)
	assert.Equal(t, "expires", e.BoundWhy)
	assert.NotContains(t, e.Summary, "tidy", "the queue's line is host-written, not the model's plan")
	assert.False(t, r.svc.Chrome().RenderDialogs(nil), "no modal with the queue installed")
}

func TestAConfirmationIsCritical(t *testing.T) {
	r, g := approvedRig(t, ModeAct)
	att := &attention.Service{Levels: &attention.Levels{}}
	att.Queue = attention.NewQueue(att.Levels, 0)
	att.Queue.AddSource(r.svc)
	require.Equal(t, "proposed", r.call(g, "x1", "export", "{}").Phase)
	open, _ := att.Queue.Snapshot(time.Now())
	require.Len(t, open, 1)
	assert.Equal(t, attention.KindConfirmation, open[0].Kind)
	assert.Equal(t, attention.LevelCritical, open[0].Level)
}

func TestTheFloodLimitRefusesARequest(t *testing.T) {
	r, att := queueRig(t, 1)
	ctx := context.Background()
	_, _, err := r.cli.RequestKey(ctx, GrantRequest{Conversation: "c1", Entries: []GrantEntry{{Instance: 7, Mode: ModeAct}}})
	require.NoError(t, err)
	_, _, err = r.cli.RequestKey(ctx, GrantRequest{Conversation: "c1", Entries: []GrantEntry{{Instance: 7, Mode: ModeAct}}})
	var refused *RefusedError
	require.True(t, errors.As(err, &refused))
	assert.Contains(t, refused.Reason, "fewer and broader")
	_, _, err = r.cli.RequestKey(ctx, GrantRequest{Conversation: "c2", Entries: []GrantEntry{{Instance: 7, Mode: ModeAct}}})
	require.NoError(t, err, "another conversation is its own stream")
	assert.Len(t, waitingKinds(att), 2)
}

func TestTheFloodLimitRefusesAWidening(t *testing.T) {
	r, _ := queueRig(t, 1)
	got := make(chan Grant, 1)
	go func() {
		g, _ := r.cli.Request(context.Background(), GrantRequest{Entries: []GrantEntry{{Instance: 7, Mode: ModeObserve}}})
		got <- g
	}()
	r.person(true, nil)
	g := <-got
	out := r.call(g, "w", "set_text", `{"text":"agent"}`)
	assert.Equal(t, "refused", out.Phase, "the stream spent its one item on the grant request")
	assert.Contains(t, out.Reason, "fewer and broader")
}

// A suggestion waits its turn: only a command that writes outside the app
// opens a card on its own.
func TestASuggestionIsYourTurn(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	att := &attention.Service{Levels: &attention.Levels{}}
	att.Queue = attention.NewQueue(att.Levels, 0)
	att.Queue.AddSource(r.svc)
	require.Equal(t, "proposed", r.call(g, "w", "set_text", `{"text":"x"}`).Phase)
	open, _ := att.Queue.Snapshot(time.Now())
	require.Len(t, open, 1)
	assert.Equal(t, attention.KindSuggestion, open[0].Kind)
	assert.Equal(t, attention.LevelYourTurn, open[0].Level)
	assert.Empty(t, att.Queue.TakeOpens(open))
}

// What a task suggests in one window is one item, counted once against the
// flood limit (ADR-0431 §SD7).
func TestSuggestionsOfATaskAreOneItem(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	att := &attention.Service{Levels: &attention.Levels{}, Flood: attention.NewFlood(1, 0)}
	att.Queue = attention.NewQueue(att.Levels, 0)
	att.Queue.AddSource(r.svc)
	r.svc.cfg.Attention = att
	for _, k := range []string{"a", "b", "c"} {
		require.Equal(t, "proposed", r.call(g, k, "set_text", `{"text":"x"}`).Phase, "one item, one count")
	}
	open, _ := att.Queue.Snapshot(time.Now())
	require.Len(t, open, 1)
	assert.Contains(t, open[0].Summary, "suggests 3 changes in Doc", "a window by its title")
	r.svc.mu.Lock()
	list := r.svc.suggestionsOf(open[0].Key)
	r.svc.mu.Unlock()
	require.Len(t, list, 3)

	r.svc.rejectProposal(list[0])
	open, _ = att.Queue.Snapshot(time.Now())
	require.Len(t, open, 1)
	assert.Contains(t, open[0].Summary, "2 changes")
}

// Two suggested changes of one resource expect the same revision. Accepting
// both applies both, in the order they were made; a change by somebody else
// still stops the ones after it (ADR-0431 §SD7).
func TestAcceptingSuggestionsOfOneResourceInTurn(t *testing.T) {
	type step func(r *rig, list []proposalRef)
	settle := func(r *rig, p proposalRef) (res suggestionResult) {
		require.Eventually(t, func() bool {
			r.host.frame(7)
			r.svc.mu.Lock()
			defer r.svc.mu.Unlock()
			r.svc.poll(p.t, p.rec)
			res = resultOf(p.rec)
			return !res.pending && !res.running
		}, 2*time.Second, 5*time.Millisecond)
		return
	}
	accept := func(i int, applied bool) step {
		return func(r *rig, list []proposalRef) {
			why := r.svc.accept(list[i])
			assert.Equal(t, applied, why == "", why)
			assert.Equal(t, applied, !settle(r, list[i]).failed)
		}
	}
	person := func(r *rig, _ []proposalRef) {
		r.host.person(7, func(d *doc) { d.text = "the person's" })
		r.host.frame(7)
	}
	for name, tc := range map[string]struct {
		steps []step
		text  string
	}{
		"in order":            {[]step{accept(0, true), accept(1, true), accept(2, true)}, "third"},
		"one left out":        {[]step{accept(0, true), accept(2, true)}, "third"},
		"the earlier is late": {[]step{accept(1, true), accept(0, false), accept(2, true)}, "third"},
		"the person between":  {[]step{accept(0, true), person, accept(1, false)}, "the person's"},
	} {
		t.Run(name, func(t *testing.T) {
			r, g := approvedRig(t, ModeSuggest)
			r.call(g, "q", "get_text", "{}")
			var list []proposalRef
			for _, x := range []string{"first", "second", "third"} {
				require.Equal(t, "proposed", r.call(g, x, "set_text", `{"text":"`+x+`"}`).Phase)
			}
			r.svc.mu.Lock()
			list = r.svc.proposals(7, false)
			r.svc.mu.Unlock()
			require.Len(t, list, 3)
			for _, s := range tc.steps {
				s(r, list)
			}
			assert.Equal(t, tc.text, r.host.docs[7].text)
		})
	}
}

// An accepted change that was not carried out is told on its card.
func TestAnAcceptedChangeThatIsStaleSaysSo(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	r.call(g, "q", "get_text", "{}")
	require.Equal(t, "proposed", r.call(g, "w", "set_text", `{"text":"x"}`).Phase)
	r.svc.mu.Lock()
	p := r.svc.proposals(7, false)[0]
	r.svc.mu.Unlock()
	r.host.person(7, func(d *doc) { d.text = "the person's" })
	r.host.frame(7)
	assert.Equal(t, staleWhy, r.svc.accept(p))
	assert.NotEmpty(t, r.svc.accept(p), "nor a second time")

	inst := &Chrome{svc: r.svc}
	key := suggestionsKey(p.t, 7)
	assert.False(t, inst.CardOutcome(key).Answered)
	inst.remember(key, shownCard{suggestions: []proposalRef{p}, answered: true})
	o := inst.CardOutcome(key)
	assert.True(t, o.Answered)
	assert.Contains(t, o.Problem, staleWhy)
}

// Suggestions after a round the person answered are a round of their own: what
// was not applied before stays readable and does not end the card again.
func TestANewRoundOfSuggestions(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	waiting := func(key string) (list []proposalRef) {
		require.Equal(t, "proposed", r.call(g, key, "set_text", `{"text":"`+key+`"}`).Phase)
		r.svc.mu.Lock()
		defer r.svc.mu.Unlock()
		return r.svc.proposals(7, false)
	}
	var shown shownCard
	join := func(list []proposalRef) {
		r.svc.mu.Lock()
		defer r.svc.mu.Unlock()
		shown.join(list)
	}
	r.call(g, "q", "get_text", "{}")
	join(waiting("late"))
	join(waiting("no"))
	require.Len(t, shown.suggestions, 2)
	r.host.person(7, func(d *doc) { d.text = "the person's" })
	r.host.frame(7)
	assert.Equal(t, staleWhy, r.svc.accept(shown.suggestions[0]))
	r.svc.rejectProposal(shown.suggestions[1])
	shown.answered = true

	inst := &Chrome{svc: r.svc}
	inst.remember("k", shown)
	assert.NotEmpty(t, inst.CardOutcome("k").Problem)
	_, err := r.cli.Turn(context.Background(), g.Handle)
	require.NoError(t, err)
	next := waiting("again")
	require.Len(t, next, 1)
	join(next)
	join(next)
	require.Len(t, shown.suggestions, 2, "the one not applied, and the new one")
	assert.Equal(t, 1, shown.told)
	assert.False(t, shown.answered)
	r.svc.rejectProposal(next[0])
	shown.answered = true
	inst.remember("k", shown)
	assert.Equal(t, attention.CardOutcome{Answered: true}, inst.CardOutcome("k"))
}

// A suggestion that writes outside the app says so, and which destination of
// the grant covers it (ADR-0431 §SD7).
func TestASuggestionOutsideTheAppSaysSo(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	r.widen(g, "publish:report_")
	note := func(key string, op string, args string) string {
		require.Equal(t, "proposed", r.call(g, key, op, args).Phase)
		r.svc.mu.Lock()
		defer r.svc.mu.Unlock()
		for _, rec := range r.svc.tasks[g.Handle].keys {
			if rec.key == key {
				return outsideNote(rec)
			}
		}
		t.Fatal("no such call")
		return ""
	}
	assert.Contains(t, note("covered", "publish_text", `{"name":"report_q3"}`), "publish:report_")
	assert.Empty(t, note("confirmed", "publish_text", `{"name":"other"}`), "the confirmation has its own words")
	assert.Empty(t, note("inside", "set_text", `{"text":"x"}`))
}
