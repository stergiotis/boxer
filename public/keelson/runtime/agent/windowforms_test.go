package agent

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	"github.com/stergiotis/boxer/public/keelson/runtime/suggestions"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// shownFor has window 7 show ids, and lets the time pass in which its buttons
// are off.
func shownFor(r *rig, ids ...string) {
	r.svc.SuggestionsDrawn(7, ids)
	r.svc.mu.Lock()
	defer r.svc.mu.Unlock()
	form := r.svc.forms[7]
	form.answeredAt = time.Time{}
	for rec := range form.drawn {
		form.drawn[rec] = time.Now().Add(-time.Minute)
	}
}

func idsOf(list []suggestions.Change) (ids []string) {
	for _, ch := range list {
		ids = append(ids, ch.Id)
	}
	return
}

// A window lists what is suggested to it, answers it, and is told once how it
// turned out (ADR-0433 §SD7).
func TestAWindowAnswersWhatIsSuggestedToIt(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	r.call(g, "read", "get_text", "{}")
	require.Equal(t, "proposed", r.call(g, "a", "append_text", `{"text":" one"}`).Phase)
	require.Equal(t, "proposed", r.call(g, "b", "append_text", `{"text":" two"}`).Phase)

	assert.Empty(t, r.svc.SuggestionsIn(8), "another window's")
	list := r.svc.SuggestionsIn(7)
	require.Len(t, list, 2)
	assert.Equal(t, "append_text", list[0].Operation)
	args, err := buscodec.Decode[setTextArgs](list[0].Args)
	require.NoError(t, err)
	assert.Equal(t, " one", args.Text)
	assert.Equal(t, "a", list[0].Key)
	assert.Contains(t, list[0].Writer, "task:")
	assert.Equal(t, suggestions.StateWaiting, list[0].State)
	assert.Positive(t, list[0].Settling)

	assert.False(t, r.svc.AnswerSuggestion(7, list[0].Id, true), "not drawn")
	r.svc.SuggestionsDrawn(7, idsOf(list))
	assert.False(t, r.svc.AnswerSuggestion(7, list[0].Id, true), "drawn just now")
	shownFor(r, idsOf(list)...)
	assert.False(t, r.svc.AnswerSuggestion(8, list[0].Id, true), "from another window")
	require.True(t, r.svc.AnswerSuggestion(7, list[0].Id, true))
	assert.False(t, r.svc.AnswerSuggestion(7, list[0].Id, true), "answered already")
	assert.False(t, r.svc.AnswerSuggestion(7, list[1].Id, true), "the press may have been the last one's")
	shownFor(r, list[1].Id)
	assert.False(t, r.svc.AnswerSuggestion(7, list[1].Id, true), "one runs at a time")

	require.Eventually(t, func() bool {
		r.host.frame(7)
		for _, ch := range r.svc.SuggestionsIn(7) {
			if ch.Id == list[0].Id && ch.State == suggestions.StateApplied {
				return ch.Outcome != ""
			}
		}
		return false
	}, 5*time.Second, 2*time.Millisecond)
	assert.Equal(t, "start one", r.host.docs[7].text)
	left := r.svc.SuggestionsIn(7)
	require.Len(t, left, 1, "told once")

	shownFor(r, left[0].Id)
	require.True(t, r.svc.AnswerSuggestion(7, left[0].Id, false))
	left = r.svc.SuggestionsIn(7)
	require.Len(t, left, 1)
	assert.Equal(t, suggestions.StateRejected, left[0].State)
	assert.Empty(t, r.svc.SuggestionsIn(7))

	r.svc.mu.Lock()
	defer r.svc.mu.Unlock()
	for _, task := range r.svc.tasks {
		assert.Equal(t, ConsentWindowPerson, task.keys["a"].consent)
	}
}

// A command that takes any revision is not stale because something else in
// what it writes changed; one held to a revision is.
func TestOnlyACommandHeldToARevisionGoesStale(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	r.call(g, "read", "get_text", "{}")
	r.call(g, "any", "append_text", `{"text":"!"}`)
	r.call(g, "held", "set_text", `{"text":"x"}`)
	r.host.person(7, func(d *doc) { d.text = "person" })
	r.host.frame(7)
	list := r.svc.SuggestionsIn(7)
	require.Len(t, list, 2)
	assert.False(t, list[0].Stale)
	assert.True(t, list[1].Stale)
}

// What writes outside the app is asked for by the host, never by the window.
func TestAWindowIsNotGivenWhatWritesOutsideTheApp(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	require.Equal(t, "proposed", r.call(g, "x", "export", "{}").Phase)
	assert.Empty(t, r.svc.SuggestionsIn(7))
}

// An item has its form in the window once that shows every change of it, and
// not while the window goes without a frame.
func TestSuggestionsHaveTheirFormWhereTheyAreAllDrawn(t *testing.T) {
	r, g := approvedRig(t, ModeSuggest)
	r.call(g, "a", "append_text", `{"text":"1"}`)
	r.call(g, "b", "append_text", `{"text":"2"}`)
	formIn := func() (in uint64) {
		for it := range r.svc.WaitingItems() {
			require.Equal(t, attention.KindSuggestion, it.Kind)
			in = it.FormIn
		}
		return
	}
	assert.Zero(t, formIn())
	ids := idsOf(r.svc.SuggestionsIn(7))
	r.svc.SuggestionsDrawn(7, ids[:1])
	assert.Zero(t, formIn(), "the card has the other one")
	r.svc.SuggestionsDrawn(7, ids)
	assert.EqualValues(t, 7, formIn())
	r.svc.mu.Lock()
	mine := r.svc.proposals(7, false)
	assert.False(t, r.svc.drawnInWindow(mine, 7, windowNames{stalled: map[uint64]bool{7: true}}))
	r.svc.mu.Unlock()
	r.svc.SuggestionsDrawn(7, nil)
	assert.Zero(t, formIn())
}
