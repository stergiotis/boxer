package attentionchrome

import (
	"iter"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/attention"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// A window's own request opens at once while the person works there, once;
// another window's waits in the queue, and so does one of a kind not its own.
func TestARequestOpensFromTheWindowThePersonIsIn(t *testing.T) {
	entry := func(key string, kind string, window uint64) attention.Entry {
		return attention.Entry{Item: attention.Item{Key: key, Kind: kind, Instance: window}}
	}
	active, last := uint64(1), uint64(2)
	inst := &Chrome{svc: &attention.Service{}, activeW: func() uint64 { return active }, lastInW: func() uint64 { return last }}
	inst.entries = []attention.Entry{
		entry("active", attention.KindGrantRequest, 1),
		entry("last-input", attention.KindWidening, 2),
		entry("elsewhere", attention.KindConfirmation, 3),
		entry("question", attention.KindQuestion, 1),
		entry("no-window", attention.KindGrantRequest, 0),
	}
	inst.openOwnRequests()
	assert.Equal(t, map[string]bool{"active": true, "last-input": true}, inst.due)

	inst.due = nil
	inst.openOwnRequests()
	assert.Empty(t, inst.due, "each once: a card the person closed stays closed")
}

// A card whose item went stays to say why, unless the person settled it.
func TestAnOpenCardOutlivesItsItem(t *testing.T) {
	left := func(key string, window uint64, expired bool, decided bool) []attention.Left {
		return []attention.Left{{Entry: attention.Entry{Item: attention.Item{Key: key, Instance: window}}, Expired: expired, Decided: decided}}
	}
	for name, tc := range map[string]struct {
		left  []attention.Left
		stays bool
		says  string
	}{
		"expired":             {left("shown", 1, true, false), true, "expired"},
		"withdrawn elsewhere": {left("shown", 2, false, false), true, "no longer waits"},
		"answered in front":   {left("shown", 1, false, false), false, ""},
		"decided":             {left("shown", 2, false, true), false, ""},
	} {
		inst := &Chrome{activeW: func() uint64 { return 1 }, card: "shown"}
		inst.endCard(left("another", 2, true, false))
		assert.Nil(t, inst.ended, "another item's end is not the card's")
		inst.endCard(tc.left)
		if !tc.stays {
			assert.Empty(t, inst.card, name)
			continue
		}
		assert.Equal(t, "shown", inst.card, name)
		assert.Contains(t, endedText(*inst.ended, attention.CardOutcome{}), tc.says, name)
	}
}

type items struct{ list []attention.Item }

func (inst *items) WaitingItems() iter.Seq[attention.Item] { return slices.Values(inst.list) }

// The card shows one item. An arrival, whatever its level, waits until the
// person is done with it (ADR-0431 §SD5).
func TestOneCardAtATimeInTheQueuesOrder(t *testing.T) {
	t0 := time.Now().Add(-time.Minute)
	src := &items{list: []attention.Item{{Key: "first", Kind: attention.KindConfirmation, Created: t0.Add(time.Second)}}}
	svc := &attention.Service{Queue: attention.NewQueue(nil, 0), Presence: attention.NewPresence(0, t0)}
	svc.Queue.AddSource(src)
	inst := &Chrome{svc: svc}
	refresh := func() {
		inst.read = time.Time{}
		inst.refresh(time.Now())
	}
	refresh()
	assert.Equal(t, "first", inst.card)

	src.list = append(src.list,
		attention.Item{Key: "newer", Kind: attention.KindConfirmation, Created: t0.Add(3 * time.Second)},
		attention.Item{Key: "older", Kind: attention.KindConfirmation, Created: t0},
		attention.Item{Key: "quiet", Kind: attention.KindQuestion, Created: t0})
	refresh()
	assert.Equal(t, "first", inst.card, "an arrival does not take the card")

	svc.Queue.Decided("first")
	inst.closeCard()
	src.list = src.list[1:]
	refresh()
	assert.Equal(t, "older", inst.card, "the oldest of those that open by themselves")
	inst.cardSince = t0
	inst.cardOpen = false
	inst.takeCross(time.Now())
	refresh()
	assert.Equal(t, "newer", inst.card)
	assert.True(t, inst.entries[0].Acked, "the cross is seen")
	inst.closeCard()
	refresh()
	assert.Empty(t, inst.card, "a question waits to be asked for")
	assert.Len(t, inst.entries, 3, "what was closed is still counted")

	inst.next()
	assert.Equal(t, "older", inst.card)
	inst.next()
	inst.next()
	assert.Equal(t, "quiet", inst.card)
	inst.next()
	assert.Equal(t, "older", inst.card, "around")
}

// A press on the cross meant for the item before does not close the one that
// took its place (ADR-0431 §SD6).
func TestTheCrossSettles(t *testing.T) {
	inst := &Chrome{svc: &attention.Service{Queue: attention.NewQueue(nil, 0)}}
	inst.openCard("a")
	inst.cardOpen = false
	inst.takeCross(time.Now())
	assert.Equal(t, "a", inst.card)
	assert.True(t, inst.cardOpen)
	inst.cardOpen = false
	inst.takeCross(time.Now().Add(attention.CardSettle))
	assert.Empty(t, inst.card)
}

// carries is a source that carries answers out itself.
type carries struct {
	items
	out attention.CardOutcome
}

func (inst *carries) OwnsCard(string) bool                               { return true }
func (inst *carries) RenderCard(string, *c.WidgetIdStack) (decided bool) { return }
func (inst *carries) ForgetCard(string)                                  {}
func (inst *carries) CardOutcome(string) attention.CardOutcome           { return inst.out }

// A card whose answers are carried out by its source goes when they were, and
// stays to say what was not (ADR-0431 §SD7).
func TestACardStaysForAnAnswerNotCarriedOut(t *testing.T) {
	for name, problem := range map[string]string{"carried out": "", "not": "Not applied"} {
		src := &carries{items: items{list: []attention.Item{{Key: "s", Kind: attention.KindSuggestion, Created: time.Now()}}}}
		inst := &Chrome{svc: &attention.Service{Queue: attention.NewQueue(nil, 0), Presence: attention.NewPresence(0, time.Now())},
			activeW: func() uint64 { return 1 }}
		inst.AddSource(src, src)
		refresh := func() {
			inst.read = time.Time{}
			inst.refresh(time.Now())
		}
		refresh()
		inst.next()
		src.list, src.out = nil, attention.CardOutcome{Answered: true, Running: true}
		refresh()
		assert.Equal(t, "s", inst.card, name)
		refresh()
		assert.Equal(t, "s", inst.card, "%s: it still runs", name)
		src.out = attention.CardOutcome{Answered: true, Problem: problem}
		refresh()
		if problem == "" {
			assert.Empty(t, inst.card, name)
			continue
		}
		require.NotNil(t, inst.ended)
		assert.Equal(t, problem, endedText(*inst.ended, inst.outcome()))
		src.list = []attention.Item{{Key: "s", Kind: attention.KindSuggestion, Created: time.Now()}}
		refresh()
		assert.Nil(t, inst.ended, "the item waits again")
	}
}

// The form the person went to from its card is not covered by the next card
// while they are there.
func TestTheNextCardWaitsForTheFormThePersonWentTo(t *testing.T) {
	now := time.Now()
	src := &items{list: []attention.Item{
		{Key: "form", Kind: attention.KindConfirmation, Created: now.Add(-time.Minute), Instance: 7, HasForm: true},
		{Key: "next", Kind: attention.KindConfirmation, Created: now, Instance: 9}}}
	svc := &attention.Service{Queue: attention.NewQueue(nil, 0), Presence: attention.NewPresence(0, now)}
	svc.Queue.AddSource(src)
	active := uint64(1)
	inst := &Chrome{svc: svc, activeW: func() uint64 { return active }}
	refresh := func() {
		inst.read = time.Time{}
		inst.refresh(time.Now())
	}
	refresh()
	require.Equal(t, "form", inst.card)
	// As renderCard does on Open window.
	active = 7
	inst.answerKey, inst.answerUntil = "form", now.Add(answerHold)
	inst.closeCard()
	refresh()
	assert.Empty(t, inst.card)
	active = 1
	refresh()
	assert.Equal(t, "next", inst.card, "they left it")
}

// A card whose item ended does not keep a critical one from opening, once it
// had a moment to be read; the expiry's highlight stays then.
func TestAnEndedCardGivesWay(t *testing.T) {
	now := time.Now()
	svc := attention.NewService()
	src := &items{list: []attention.Item{{Key: "late", Kind: attention.KindGrantRequest, Created: now.Add(-time.Hour), Bound: now.Add(-time.Second)}}}
	svc.Queue.AddSource(src)
	inst := &Chrome{svc: svc, activeW: func() uint64 { return 1 }}
	refresh := func() {
		inst.read = time.Time{}
		inst.refresh(time.Now())
	}
	refresh()
	inst.openCard("late")
	src.list = []attention.Item{{Key: "critical", Kind: attention.KindConfirmation, Created: now}}
	refresh()
	require.NotNil(t, inst.ended)
	assert.Equal(t, "late", inst.card, "the person is reading it")
	inst.endedAt = now.Add(-endedHold)
	refresh()
	assert.Equal(t, "critical", inst.card)
	assert.Nil(t, inst.ended)
	assert.Len(t, svc.Notices.List(), 1)
}
