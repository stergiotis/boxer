package attention

import (
	"iter"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeSource struct{ items []Item }

func (inst *fakeSource) WaitingItems() iter.Seq[Item] { return slices.Values(inst.items) }

var t0 = time.Date(2026, 10, 11, 14, 0, 0, 0, time.UTC)

func keys(es []Entry) (out []string) {
	for _, e := range es {
		out = append(out, e.Key)
	}
	return
}

func TestOrderByLevelThenAge(t *testing.T) {
	src := &fakeSource{items: []Item{
		{Key: "q-old", Kind: KindQuestion, Created: t0},
		{Key: "confirm", Kind: KindConfirmation, Created: t0.Add(3 * time.Minute)},
		{Key: "grant", Kind: KindGrantRequest, Created: t0.Add(time.Minute)},
	}}
	q := NewQueue(nil, 0)
	q.AddSource(src)
	open, shelved := q.Snapshot(t0.Add(4 * time.Minute))
	assert.Equal(t, []string{"confirm", "q-old", "grant"}, keys(open))
	assert.Empty(t, shelved)
}

func TestWaitingNeverBelowYourTurn(t *testing.T) {
	src := &fakeSource{items: []Item{{Key: "odd", Kind: "turn", Created: t0}}}
	q := NewQueue(nil, 0)
	q.AddSource(src)
	open, _ := q.Snapshot(t0)
	require.Len(t, open, 1)
	assert.Equal(t, LevelYourTurn, open[0].Level)
}

func TestShelveIsBoundedAndReturns(t *testing.T) {
	it := Item{Key: "w", Kind: KindWidening, Created: t0, Bound: t0.Add(20 * time.Minute), BoundWhy: "expires"}
	src := &fakeSource{items: []Item{it}}
	q := NewQueue(nil, 0)
	q.AddSource(src)
	q.Snapshot(t0)
	until, ok := q.Shelve(it, t0.Add(time.Hour), t0)
	require.True(t, ok)
	assert.Equal(t, it.Bound, until, "shelving extends no clock")
	open, shelved := q.Snapshot(t0.Add(10 * time.Minute))
	assert.Empty(t, open)
	assert.Equal(t, []string{"w"}, keys(shelved))
	open, _ = q.Snapshot(t0.Add(20 * time.Minute))
	require.Len(t, open, 1)
	assert.False(t, open[0].Acked, "back from the shelf, unacknowledged")
	_, ok = q.Shelve(it, t0.Add(time.Hour), t0.Add(25*time.Minute))
	assert.False(t, ok, "past its bound")
}

func TestEscalationAndOpens(t *testing.T) {
	src := &fakeSource{items: []Item{
		{Key: "q", Kind: KindQuestion, Created: t0},
		{Key: "c", Kind: KindConfirmation, Created: t0},
	}}
	q := NewQueue(nil, 5*time.Minute)
	q.AddSource(src)
	open, _ := q.Snapshot(t0.Add(time.Minute))
	assert.Equal(t, []string{"c"}, q.TakeOpens(open), "a critical item opens at once")
	assert.Empty(t, q.TakeOpens(open), "once")
	open, _ = q.Snapshot(t0.Add(6 * time.Minute))
	assert.Equal(t, []string{"q"}, q.TakeOpens(open), "escalated after the interval")

	src.items = append(src.items, Item{Key: "q2", Kind: KindQuestion, Created: t0})
	open, _ = q.Snapshot(t0.Add(6 * time.Minute))
	q.Acknowledge(open[2].Item, t0.Add(6*time.Minute))
	open, _ = q.Snapshot(t0.Add(7 * time.Minute))
	assert.Empty(t, q.TakeOpens(open), "acknowledged items do not escalate")
}

func TestStateDroppedWithItem(t *testing.T) {
	it := Item{Key: "g", Kind: KindGrantRequest, Created: t0}
	src := &fakeSource{items: []Item{it}}
	q := NewQueue(nil, 0)
	q.AddSource(src)
	q.Snapshot(t0)
	var acts []ActE
	q.SetOnAct(func(a ActE, _ Item, _ time.Time) { acts = append(acts, a) })
	q.Acknowledge(it, t0)
	src.items = nil
	q.Snapshot(t0)
	src.items = []Item{it}
	open, _ := q.Snapshot(t0)
	assert.False(t, open[0].Acked)
	assert.Equal(t, []ActE{ActAcknowledge}, acts)
}

func TestFlood(t *testing.T) {
	f := NewFlood(2, 3)
	ok, _ := f.Admit("a", t0)
	assert.True(t, ok)
	ok, _ = f.Admit("a", t0)
	assert.True(t, ok)
	ok, why := f.Admit("a", t0)
	assert.False(t, ok, "per stream")
	assert.Contains(t, why, "this conversation")
	ok, _ = f.Admit("b", t0)
	assert.True(t, ok)
	ok, why = f.Admit("c", t0)
	assert.False(t, ok, "per person")
	assert.Contains(t, why, "decisions were asked")
	ok, _ = f.Admit("a", t0.Add(FloodWindow+time.Second))
	assert.True(t, ok, "the window slides")
	var none *Flood
	ok, _ = none.Admit("a", t0)
	assert.True(t, ok)
}

// Pending reads the queue as Snapshot shows it and changes nothing: an item
// it sees first is still new to the next Snapshot.
func TestPendingKeepsNoState(t *testing.T) {
	it := Item{Key: "w", Kind: KindWidening, Created: t0, Bound: t0.Add(20 * time.Minute)}
	src := &fakeSource{items: []Item{it, {Key: "q", Kind: KindQuestion, Created: t0.Add(time.Minute)}}}
	q := NewQueue(nil, 0)
	q.AddSource(src)
	assert.Equal(t, []string{"w", "q"}, keys(q.Pending(t0)))
	assert.Empty(t, q.state, "a read leaves no state behind")

	q.Snapshot(t0)
	_, ok := q.Shelve(it, t0.Add(10*time.Minute), t0)
	require.True(t, ok)
	es := q.Pending(t0.Add(time.Minute))
	require.Len(t, es, 2)
	assert.Equal(t, t0.Add(10*time.Minute), es[0].ShelvedUntil, "a shelved item is in the read, with its shelf")
	es = q.Pending(t0.Add(15 * time.Minute))
	assert.True(t, es[0].ShelvedUntil.IsZero(), "a shelf come due reads as back")
	_, shelved := q.Snapshot(t0.Add(5 * time.Minute))
	assert.Equal(t, []string{"w"}, keys(shelved), "the read did not take the shelf down")
}

// What left the queue is handed over once, with what the queue knows of why.
func TestTheQueueTellsWhatLeft(t *testing.T) {
	src := &fakeSource{items: []Item{
		{Key: "expires", Kind: KindGrantRequest, Created: t0, Bound: t0.Add(time.Minute)},
		{Key: "decided", Kind: KindQuestion, Created: t0},
		{Key: "withdrawn", Kind: KindQuestion, Created: t0, Instance: 3},
	}}
	q := NewQueue(nil, 0)
	q.AddSource(src)
	q.Snapshot(t0)
	assert.Empty(t, q.TakeLeft())
	q.Decided("decided")
	src.items = nil
	q.Snapshot(t0.Add(2 * time.Minute))
	left := make(map[string]Left, 3)
	for _, l := range q.TakeLeft() {
		left[l.Key] = l
	}
	require.Len(t, left, 3)
	assert.True(t, left["expires"].Expired)
	assert.True(t, left["decided"].Decided)
	assert.False(t, left["withdrawn"].Expired || left["withdrawn"].Decided)
	assert.Equal(t, uint64(3), left["withdrawn"].Instance)
	assert.Empty(t, q.TakeLeft())
}

// A question whose form is in front of the person opens no card; it opens
// once they work elsewhere, and not while they are away (ADR-0431 §SD2).
func TestAFormInFrontOpensNoCard(t *testing.T) {
	src := &fakeSource{items: []Item{
		{Key: "form", Kind: KindConfirmation, Created: t0, Instance: 7, HasForm: true},
		{Key: "no-form", Kind: KindConfirmation, Created: t0, Instance: 7},
	}}
	p := NewPresence(0, t0)
	q := NewQueue(nil, 0)
	q.AddSource(src)
	q.SetPresence(p)
	p.SetWindow(7)
	open, _ := q.Snapshot(t0)
	assert.Equal(t, []string{"no-form"}, q.TakeOpens(open))
	p.Set(StatusBusy, t0)
	assert.Empty(t, q.TakeOpens(open), "Busy is there too")
	p.SetWindow(8)
	assert.Equal(t, []string{"form"}, q.TakeOpens(open))
}

func TestASeenItemDoesNotOpenByItself(t *testing.T) {
	it := Item{Key: "c", Kind: KindConfirmation, Created: t0}
	q := NewQueue(nil, 0)
	q.AddSource(&fakeSource{items: []Item{it}})
	open, _ := q.Snapshot(t0)
	q.Acknowledge(it, t0)
	assert.Empty(t, q.TakeOpens(open))
}

// A question with its form in the active window keeps its opening while the
// person is away: their absence does not spend it (ADR-0431 §SD2).
func TestAwayDoesNotSpendAFormsOpening(t *testing.T) {
	src := &fakeSource{items: []Item{{Key: "form", Kind: KindConfirmation, Created: t0, Instance: 7, HasForm: true}}}
	p := NewPresence(0, t0)
	q := NewQueue(nil, 0)
	q.AddSource(src)
	q.SetPresence(p)
	opens := func() []string {
		open, _ := q.Snapshot(t0)
		return q.TakeOpens(open)
	}
	p.SetWindow(7)
	assert.Empty(t, opens())
	p.Set(StatusAway, t0)
	assert.Empty(t, opens())
	p.Set(StatusHere, t0)
	assert.Empty(t, opens())
	p.SetWindow(8)
	assert.Equal(t, []string{"form"}, opens())
}

// Seen covers what the person saw. An item that grows waits again, from then;
// Later holds, and the away log has the growth (ADR-0431 §SD8).
func TestASeenItemThatGrowsWaitsAgain(t *testing.T) {
	src := &fakeSource{items: []Item{{Key: "s", Kind: KindSuggestion, Created: t0, Updated: t0}}}
	p := NewPresence(0, t0)
	q := NewQueue(nil, 5*time.Minute)
	q.AddSource(src)
	q.SetPresence(p)
	open, _ := q.Snapshot(t0)
	q.Acknowledge(open[0].Item, t0)
	open, _ = q.Snapshot(t0.Add(10 * time.Minute))
	assert.True(t, open[0].Acked)

	p.Set(StatusAway, t0.Add(10*time.Minute))
	src.items[0].Updated = t0.Add(20 * time.Minute)
	open, _ = q.Snapshot(t0.Add(20 * time.Minute))
	assert.False(t, open[0].Acked)
	assert.False(t, open[0].Escalated, "it waits from the growth, not from the first change")
	assert.False(t, q.Pending(t0.Add(20 * time.Minute))[0].Escalated)
	p.Set(StatusHere, t0.Add(21*time.Minute))
	l, ok := p.Returned()
	require.True(t, ok)
	assert.Equal(t, AwayArrived, l.Entries[0].What)
	open, _ = q.Snapshot(t0.Add(26 * time.Minute))
	assert.True(t, open[0].Escalated)
	assert.Equal(t, []string{"s"}, q.TakeOpens(open))

	_, ok = q.Shelve(open[0].Item, t0.Add(41*time.Minute), t0.Add(26*time.Minute))
	require.True(t, ok)
	src.items[0].Updated = t0.Add(30 * time.Minute)
	open, shelved := q.Snapshot(t0.Add(30 * time.Minute))
	assert.Empty(t, open)
	assert.Len(t, shelved, 1, "they asked for that time")
}
