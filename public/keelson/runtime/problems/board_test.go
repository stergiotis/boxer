package problems

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/lifetime"
)

func newTestBoard(t *testing.T) (b *Board, logs *bytes.Buffer, clock *time.Time) {
	t.Helper()
	logs = &bytes.Buffer{}
	b = NewBoard("test", 7, zerolog.New(logs))
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	clock = &now
	b.now = func() time.Time { return *clock }
	return
}

func TestSetReplacesAndClears(t *testing.T) {
	b, _, _ := newTestBoard(t)
	b.Set("conn", Problem{Code: "down", Message: "The server does not answer."})
	b.Set("query", Problem{Code: "syntax", Severity: SeverityWarning, Message: "The query has a syntax error."})
	s := b.Snapshot()
	require.Len(t, s.Entries, 2)
	assert.Equal(t, "down", s.Entries[0].Code, "the error sorts before the warning")
	assert.Equal(t, LifeCondition, s.Entries[0].Life)

	b.Set("conn", Problem{Code: "slow", Severity: SeverityInfo, Message: "Answers take long."})
	s = b.Snapshot()
	require.Len(t, s.Entries, 2)
	codes := []string{s.Entries[0].Code, s.Entries[1].Code}
	assert.Equal(t, []string{"syntax", "slow"}, codes)

	b.Clear("conn")
	b.Check("query", nil, Problem{})
	assert.True(t, b.Snapshot().Empty())
}

func TestRepublishIsIdempotent(t *testing.T) {
	b, logs, clock := newTestBoard(t)
	p := Problem{Code: "down", Message: "The server does not answer.", Cause: errors.New("dial tcp: refused")}
	b.Set("conn", p)
	v := b.Snapshot().Version
	id := b.Snapshot().Entries[0].Id
	*clock = clock.Add(time.Minute)
	for range 10 {
		b.Set("conn", p)
	}
	s := b.Snapshot()
	assert.Equal(t, v, s.Version, "an unchanged view changes nothing")
	assert.Equal(t, 1, strings.Count(logs.String(), "\n"), "logged once, at onset")

	// A changed message keeps the record's id and first-seen time.
	first := s.Entries[0].First
	b.Set("conn", Problem{Code: "down", Message: "The server stopped answering."})
	s = b.Snapshot()
	assert.NotEqual(t, v, s.Version)
	assert.Equal(t, id, s.Entries[0].Id)
	assert.Equal(t, first, s.Entries[0].First)
	assert.Equal(t, 1, strings.Count(logs.String(), "\n"), "a change of an existing record is not logged again")
}

func TestCheckDefaults(t *testing.T) {
	b, logs, _ := newTestBoard(t)
	b.Check("load", errors.New("open x.csv: no such file"), Problem{})
	e, ok := b.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "load", e.Code, "an empty code takes the source")
	assert.Equal(t, SeverityError, e.Severity)
	assert.Equal(t, "open x.csv: no such file", e.Message, "an empty message takes the cause's text")
	assert.Equal(t, "open x.csv: no such file", e.CauseText)
	assert.Contains(t, logs.String(), `"level":"error"`)
	assert.Contains(t, logs.String(), `"problem_code":"load"`)
}

func TestReportCountsAndDismisses(t *testing.T) {
	b, logs, clock := newTestBoard(t)
	b.Report("export", Problem{Code: "export_failed", Message: "The export did not finish."})
	*clock = clock.Add(time.Second)
	b.Report("export", Problem{Code: "export_failed", Message: "The export did not finish."})
	s := b.Snapshot()
	require.Len(t, s.Entries, 1)
	e := s.Entries[0]
	assert.Equal(t, LifeEvent, e.Life)
	assert.Equal(t, uint32(2), e.Count)
	assert.True(t, e.Last.After(e.First))
	assert.Equal(t, 1, strings.Count(logs.String(), "\n"))

	b.Set("conn", Problem{Code: "down"})
	condId := b.Snapshot().Source("conn").Entries[0].Id
	assert.False(t, b.Dismiss(condId), "a condition is not dismissed")
	assert.True(t, b.Dismiss(e.Id))
	assert.Len(t, b.Snapshot().Entries, 1)
}

func TestEventBound(t *testing.T) {
	b, _, _ := newTestBoard(t)
	for i := range MaxEvents + 5 {
		b.Report("s", Problem{Code: "c", Message: strings.Repeat("x", i+1)})
	}
	s := b.Snapshot()
	assert.Len(t, s.Entries, MaxEvents)
	for _, e := range s.Entries {
		assert.Greater(t, len(e.Message), 5, "the oldest went first")
	}
}

func TestOrderAndAnchors(t *testing.T) {
	b, _, clock := newTestBoard(t)
	b.Report("a", Problem{Code: "old", Severity: SeverityWarning, Message: "old"})
	*clock = clock.Add(time.Second)
	b.Report("a", Problem{Code: "new", Severity: SeverityWarning, Message: "new", Anchor: "grid"})
	b.Set("b", Problem{Code: "cond", Severity: SeverityWarning, Anchor: "grid"})
	s := b.Snapshot()
	got := []string{s.Entries[0].Code, s.Entries[1].Code, s.Entries[2].Code}
	assert.Equal(t, []string{"cond", "new", "old"}, got, "conditions first, then events newest first")
	g := s.Anchored("grid")
	assert.Len(t, g.Entries, 2)
	errs, warns, infos := s.Counts()
	assert.Equal(t, [3]int{0, 3, 0}, [3]int{errs, warns, infos})
}

func TestNormalizeClipsAndCopies(t *testing.T) {
	b, _, _ := newTestBoard(t)
	vals := make([]Value, MaxValues+3)
	args := []byte{1, 2}
	b.Set("s", Problem{Message: strings.Repeat("é", MaxMessageRunes+10), Values: vals, Action: Action{Op: "retry", Args: args}})
	args[0] = 9
	e, _ := b.Snapshot().Worst()
	assert.Len(t, e.Values, MaxValues)
	assert.Equal(t, MaxMessageRunes+1, len([]rune(e.Message)))
	assert.Equal(t, byte(1), e.Action.Args[0], "the board keeps its own copy")
}

func TestConcurrentWriters(t *testing.T) {
	b, _, _ := newTestBoard(t)
	b.now = time.Now
	b.log = zerolog.Nop() // the test buffer is not safe for concurrent writes; app loggers are
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				src := string(rune('a' + w))
				if i%2 == 0 {
					b.Set(src, Problem{Code: "c", Message: "m"})
				} else {
					b.Report(src, Problem{Code: "e", Message: "m"})
				}
				s := b.Snapshot()
				for _, e := range s.Entries {
					_ = e.Message
				}
			}
		}()
	}
	wg.Wait()
	assert.NotEmpty(t, b.Snapshot().Entries)
}

func TestAttachRegistersUntilDrained(t *testing.T) {
	r := NewRegistry()
	scope := lifetime.New(nil)
	mc := app.NewStaticMountContext("demo", zerolog.Nop(), nil, nil, nil)
	mc.SetLifetime(scope)
	mc.SetInstanceKey(42)
	mc.SetMountValue(MountKey{}, r)
	b := Attach(mc)
	b.Set("conn", Problem{Code: "down", Message: "Down."})
	rows := r.Rows()
	require.Len(t, rows, 1)
	assert.Equal(t, app.AppIdT("demo"), rows[0].AppId)
	assert.Equal(t, uint64(42), rows[0].Instance)

	scope.Retire()
	require.NoError(t, scope.Drain(t.Context()))
	assert.Empty(t, r.Rows(), "the board leaves the list when the scope has drained")
}

func TestAttachWithoutRegistry(t *testing.T) {
	mc := app.NewStaticMountContext("demo", zerolog.Nop(), nil, nil, nil)
	b := Attach(mc)
	b.Set("s", Problem{Code: "c"})
	assert.Len(t, b.Snapshot().Entries, 1)
	var nilReg *Registry
	assert.Empty(t, nilReg.Rows())
	var nilBoard *Board
	assert.True(t, nilBoard.Snapshot().Empty())
}

func TestRepublishEveryFrameDoesNotAllocate(t *testing.T) {
	b, _, _ := newTestBoard(t)
	err := errors.New("refused")
	p := Problem{Code: "down", Message: "Down.", Cause: err, Values: []Value{{Key: "host", Value: "db1"}}, Items: []string{"a", "b"}}
	b.Set("conn", p)
	allocs := testing.AllocsPerRun(100, func() { b.Set("conn", p) })
	assert.Zero(t, allocs)
	b.Check("conn", err, Problem{Code: "down", Message: "Down.", Values: []Value{{Key: "host", Value: "db1"}}, Items: []string{"a", "b"}})
	assert.Equal(t, 1, len(b.Snapshot().Entries))
}

func TestItemsAreBoundedAndWorstMessage(t *testing.T) {
	b, _, _ := newTestBoard(t)
	items := make([]string, MaxItems+5)
	b.Set("s", Problem{Code: "moved", Severity: SeverityWarning, Message: "Tables moved.", Items: items})
	e, _ := b.Snapshot().Worst()
	assert.Len(t, e.Items, MaxItems)
	assert.Equal(t, "… and 6 more", e.Items[MaxItems-1])
	assert.Equal(t, "", b.Snapshot().WorstMessage(SeverityError))
	assert.Equal(t, "Tables moved.", b.Snapshot().WorstMessage(SeverityWarning))
	b.Set("s", Problem{Code: "moved", Severity: SeverityWarning, Message: "Tables moved.", Items: items})
	assert.Len(t, b.Snapshot().Entries, 1, "a clipped republish compares equal")
}

func TestNilBoardAndWorstLine(t *testing.T) {
	var nb *Board
	nb.Set("s", Problem{})
	nb.Check("s", errors.New("x"), Problem{})
	nb.Report("s", Problem{})
	assert.False(t, nb.Dismiss(1))
	nb.DismissEvents("")
	b, _, _ := newTestBoard(t)
	b.Check("load", errors.New("open x: denied"), Problem{Message: "The file did not open."})
	assert.Equal(t, "The file did not open. (open x: denied)", b.Snapshot().WorstLine(SeverityError))
	b.Check("load", errors.New("open x: denied"), Problem{})
	assert.Equal(t, "open x: denied", b.Snapshot().WorstLine(SeverityWarning))
}

func TestAdoptAndReportId(t *testing.T) {
	early, _, _ := newTestBoard(t)
	early.Set("seed", Problem{Code: "seed_invalid", Severity: SeverityWarning})
	early.Report("image", Problem{Code: "sample_failed"})
	b, _, _ := newTestBoard(t)
	b.Set("seed", Problem{Code: "other"})
	b.Adopt(early)
	assert.True(t, early.Snapshot().Empty())
	s := b.Snapshot()
	require.Len(t, s.Entries, 2, "the adopted source replaces the board's own")
	id := b.Report("image", Problem{Code: "sample_failed"})
	e, ok := b.Snapshot().Lookup(id)
	require.True(t, ok)
	assert.Equal(t, uint32(2), e.Count, "a repeat of an adopted event counts on it")
	assert.True(t, b.Dismiss(id))
}

// uncomparableErr has a dynamic type == panics on.
type uncomparableErr struct{ parts []string }

func (inst uncomparableErr) Error() string { return strings.Join(inst.parts, ",") }

func TestUncomparableCauseDoesNotPanic(t *testing.T) {
	b, _, _ := newTestBoard(t)
	err := uncomparableErr{parts: []string{"a", "b"}}
	assert.NotPanics(t, func() {
		b.Check("s", err, Problem{Code: "c"})
		b.Check("s", uncomparableErr{parts: []string{"a", "b"}}, Problem{Code: "c"})
	})
	v := b.Snapshot().Version
	b.Check("s", uncomparableErr{parts: []string{"a", "b"}}, Problem{Code: "c"})
	assert.Equal(t, v, b.Snapshot().Version, "the same text is the same cause")
}
