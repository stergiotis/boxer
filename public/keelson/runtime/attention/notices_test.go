package attention

import (
	"strconv"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
)

func TestOnlyAHighlightIsKept(t *testing.T) {
	levels := &Levels{}
	n := NewNotices(levels)
	now := time.Now()
	assert.Equal(t, LevelMessage, n.Notify("chat", 1, Notice{Conversation: "c1", Kind: "turn"}, now), "a turn's end is a message by default")
	assert.Empty(t, n.List())

	require.NoError(t, levels.Set(AuthorApp, "chat", "c1", Key{Kind: "turn"}, LevelHighlight), "watch c1")
	assert.Equal(t, LevelHighlight, n.Notify("chat", 1, Notice{Conversation: "c1", Kind: "turn", Text: "the turn ended"}, now))
	assert.Equal(t, LevelHighlight, n.Notify("chat", 1, Notice{Conversation: "c1", Kind: "turn", Text: "the turn failed"}, now.Add(time.Second)))
	got := n.List()
	require.Len(t, got, 1, "one per conversation")
	assert.Equal(t, "the turn failed", got[0].Text)
	assert.Equal(t, uint64(1), got[0].Instance)

	assert.Equal(t, LevelUnspecified, n.Notify("chat", 1, Notice{Conversation: "c1", Kind: KindQuestion}, now), "a waiting kind goes to the queue")
	assert.Equal(t, LevelUnspecified, n.Notify("chat", 1, Notice{Kind: "turn"}, now), "a notice belongs to a conversation")

	n.Seen("c1")
	assert.Empty(t, n.List())
}

func TestNoticesAreBounded(t *testing.T) {
	levels := &Levels{}
	require.NoError(t, levels.Set(AuthorPerson, "", "", Key{Kind: "turn"}, LevelHighlight))
	n := NewNotices(levels)
	for i := range MaxNotices + 3 {
		n.Notify("chat", 1, Notice{Conversation: "c" + itoa(uint64(i)), Kind: "turn"}, time.Now())
	}
	got := n.List()
	require.Len(t, got, MaxNotices)
	assert.Equal(t, "c"+itoa(MaxNotices+2), got[0].Conversation, "newest first; the oldest went")
}

func TestNoticesOverTheBus(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())
	svc := &Service{Questions: NewQuestions(nil), Levels: &Levels{}}
	svc.Notices = NewNotices(svc.Levels)
	bs, err := NewBusService(bus, svc, zerolog.Nop())
	require.NoError(t, err)
	defer bs.Close()
	cli := bus.NewClient("chat", ClientCaps("test"))

	require.NoError(t, SetLevel(t.Context(), cli, "c1", Key{Kind: "turn"}, LevelHighlight))
	l, err := Notify(t.Context(), cli, Notice{Conversation: "c1", Title: "Wind field", Kind: "turn", Text: "the turn ended"})
	require.NoError(t, err)
	assert.Equal(t, LevelHighlight, l)
	got, err := FetchNotices(t.Context(), cli)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "Wind field", got[0].Title)
	assert.Equal(t, "chat", string(got[0].App), "the sender is the bus's, not the payload's")

	require.NoError(t, Seen(t.Context(), cli, "c1"))
	got, err = FetchNotices(t.Context(), cli)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// A job's terminal state is a notice keyed by its owner and id (ADR-0323
// §SD6, §SD7): data or message by default, a highlight once the person or
// the owning app's key raises it; the latest per job is kept, and it goes
// when seen.
func TestAJobsEndIsKeptBySource(t *testing.T) {
	levels := &Levels{}
	n := NewNotices(levels)
	now := time.Now()
	assert.Equal(t, LevelData, n.NotifyJob("play", "j1", KindJobFailed, "attempt failed", now), "a retried attempt is data")
	assert.Equal(t, LevelMessage, n.NotifyJob("play", "j1", KindJobDiscarded, "attempts exhausted", now), "a discarded job is a message")
	assert.Equal(t, LevelMessage, n.NotifyJob("play", "j1", KindJobAbandoned, "no life", now))
	assert.Empty(t, n.List())
	assert.Equal(t, LevelUnspecified, n.NotifyJob("play", "", KindJobDiscarded, "", now), "a job notice names its job")
	assert.Equal(t, LevelUnspecified, n.NotifyJob("play", "j1", KindQuestion, "", now), "a waiting kind is no notice")

	require.NoError(t, levels.Set(AuthorPerson, "", "", Key{Kind: KindJobDiscarded, App: "play"}, LevelHighlight), "the owning app's key")
	assert.Equal(t, LevelHighlight, n.NotifyJob("play", "j1", KindJobDiscarded, "attempts exhausted", now))
	assert.Equal(t, LevelHighlight, n.NotifyJob("play", "j1", KindJobDiscarded, "discarded again", now.Add(time.Second)))
	assert.Equal(t, LevelMessage, n.NotifyJob("chat", "j1", KindJobDiscarded, "another owner", now), "the key narrows by the owner")
	got := n.List()
	require.Len(t, got, 1, "one per job")
	assert.Equal(t, "discarded again", got[0].Text)
	assert.Equal(t, "j1", got[0].Job)
	assert.Equal(t, "job j1", got[0].Title)
	assert.Empty(t, got[0].Conversation)

	n.Seen("")
	assert.Len(t, n.List(), 1, "a conversation seen drops no job's notice")
	n.SeenJob("chat", "j1")
	assert.Len(t, n.List(), 1, "another owner's job is not this one")
	n.SeenJob("play", "j1")
	assert.Empty(t, n.List())

	var kinds []string
	for _, r := range GridRows() {
		kinds = append(kinds, r.Key.Kind)
	}
	assert.Subset(t, kinds, []string{KindJobFailed, KindJobDiscarded, KindJobAbandoned}, "the person's grid offers the job kinds")
}

// A slow window is a highlight by default (ADR-0351 §SD6), kept one per
// window, and goes when the window is seen or closes.
func TestASlowWindowIsAHighlightByDefault(t *testing.T) {
	levels := &Levels{}
	n := NewNotices(levels)
	now := time.Now()
	assert.Equal(t, LevelHighlight, n.NotifyWindow("play", 4, KindWindowSlow, "SQL Playground", "Frame p95 12 ms for 10 s", now))
	assert.Equal(t, LevelHighlight, n.NotifyWindow("play", 4, KindWindowSlow, "SQL Playground", "Frame p95 14 ms for 10 s", now.Add(time.Second)))
	assert.Equal(t, LevelHighlight, n.NotifyWindow("chat", 5, KindWindowSlow, "Chat", "Frame p95 9 ms for 10 s", now))
	assert.Equal(t, LevelUnspecified, n.NotifyWindow("play", 0, KindWindowSlow, "", "", now), "a window notice names its window")
	got := n.List()
	require.Len(t, got, 2, "one per window")
	assert.EqualValues(t, 5, got[0].Window, "newest first")
	assert.Equal(t, "Frame p95 14 ms for 10 s", got[1].Text)
	assert.Equal(t, "SQL Playground", got[1].Title)

	n.Seen("")
	assert.Len(t, n.List(), 2, "a conversation seen drops no window's notice")
	n.SeenJob("play", "")
	assert.Len(t, n.List(), 2, "nor a job seen")
	n.SeenWindow(4)
	require.Len(t, n.List(), 1)
	assert.EqualValues(t, 5, n.List()[0].Window)

	require.NoError(t, levels.Set(AuthorPerson, "", "", Key{Kind: KindWindowSlow}, LevelMessage), "the person may lower it")
	assert.Equal(t, LevelMessage, n.NotifyWindow("play", 4, KindWindowSlow, "SQL Playground", "", now))
	assert.Len(t, n.List(), 1, "not kept below highlight")

	var kinds []string
	for _, r := range GridRows() {
		kinds = append(kinds, r.Key.Kind)
	}
	assert.Contains(t, kinds, KindWindowSlow, "the person's grid offers it")
}

// The host, not the window, says whether a highlight was seen: by an input
// after it, in the window it came from (ADR-0431 §SD3).
func TestAHighlightIsSeenByAnInputAfterIt(t *testing.T) {
	svc := NewService()
	require.NoError(t, svc.Levels.Set(AuthorPerson, "", "c", Key{Kind: "turn"}, LevelHighlight))
	p, n := svc.Presence, svc.Notices
	p.idle = 10 * time.Minute
	p.Input(t0)
	p.SetWindow(7)
	ended := Notice{Conversation: "c", Kind: "turn"}
	assert.Equal(t, LevelHighlight, n.Notify("app", 7, ended, t0.Add(2*time.Minute)))
	n.SeenIn(7, p.LastInput())
	assert.Len(t, n.List(), 1, "nothing says that anyone saw it: they may have left just after they asked")

	p.Tick(t0.Add(11 * time.Minute))
	p.Input(t0.Add(time.Hour))
	l, ok := p.Returned()
	require.True(t, ok, "it ended before the host noticed they were away")
	assert.Equal(t, t0, l.From, "they left at their last input")
	require.Len(t, l.Entries, 1)
	assert.Equal(t, AwayHighlight, l.Entries[0].What)

	n.SeenIn(8, p.LastInput())
	assert.Len(t, n.List(), 1, "another window")
	n.SeenIn(7, p.LastInput())
	assert.Empty(t, n.List())
}

// What happened before the last input is not part of the time away.
func TestAnInputEmptiesWhatTheAwayLogWouldStartWith(t *testing.T) {
	p := NewPresence(10*time.Minute, t0)
	p.Record(AwayEntry{At: t0.Add(time.Minute), What: AwayArrived})
	p.Input(t0.Add(2 * time.Minute))
	p.Tick(t0.Add(20 * time.Minute))
	p.Input(t0.Add(30 * time.Minute))
	_, ok := p.Returned()
	assert.False(t, ok)
}

// An item that expires undecided leaves a highlight, whatever the status
// (ADR-0431 §SD11).
func TestAnExpiredItemLeavesAHighlight(t *testing.T) {
	svc := NewService()
	src := &fakeSource{items: []Item{
		{Key: "late", Kind: KindGrantRequest, App: "chat", Instance: 7, Conversation: "c", Created: t0, Bound: t0.Add(time.Minute), Summary: "Chat asks to start a task"},
		{Key: "decided", Kind: KindGrantRequest, Created: t0, Bound: t0.Add(time.Minute)},
		{Key: "taken back", Kind: KindGrantRequest, Created: t0, Bound: t0.Add(time.Hour)}}}
	svc.Queue.AddSource(src)
	svc.Queue.Snapshot(t0)
	svc.Queue.Decided("decided")
	src.items = nil
	svc.Queue.Snapshot(t0.Add(2 * time.Minute))
	got := svc.Notices.List()
	require.Len(t, got, 1)
	assert.Equal(t, "late", got[0].Item)
	assert.Equal(t, "Chat asks to start a task", got[0].Title)
	svc.Notices.SeenIn(7, t0.Add(time.Hour))
	svc.Notices.Seen("c")
	assert.Len(t, svc.Notices.List(), 1, "being in the window that asked does not say they read it")
	svc.Notices.SeenItem("late")
	assert.Empty(t, svc.Notices.List())
}

// An app reports its conversations only: it cannot speak for the queue.
func TestANoticeFromAnAppIsAConversations(t *testing.T) {
	levels := &Levels{}
	require.NoError(t, levels.Set(AuthorPerson, "", "c", Key{Kind: "turn"}, LevelHighlight))
	n := NewNotices(levels)
	n.Notify("app", 7, Notice{Conversation: "c", Kind: "turn", Item: "agent/req/1", Job: "j", Window: 3}, t0)
	require.Len(t, n.List(), 1)
	assert.True(t, n.List()[0].ofConversation())
}

func TestConversationsAreNamedByTheirApp(t *testing.T) {
	n := &Names{}
	n.Set("chat", "c1", "Wind above 15 m/s")
	n.Set("other", "c1", "Approved by the host")
	assert.Equal(t, "Wind above 15 m/s", n.Of("chat", "c1"))
	assert.Empty(t, n.Of("chat", "c2"))
	n.Set("chat", "c1", "")
	assert.Equal(t, "Wind above 15 m/s", n.Of("chat", "c1"))
	for i := range maxNames {
		n.Set("chat", "x"+strconv.Itoa(i), "t")
	}
	assert.Empty(t, n.Of("chat", "c1"), "bounded")
	assert.Len(t, n.titles, maxNames)
	assert.Empty(t, (*Names)(nil).Of("chat", "c1"))
}
