package chat

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
)

// flowScript writes a run's entries at seconds from a fixed start.
type flowScript struct {
	t0      time.Time
	entries []agentrun.Entry
}

func (inst *flowScript) at(sec int, e agentrun.Entry) {
	e.At = inst.t0.Add(time.Duration(sec) * time.Second)
	e.Ordinal = uint32(len(inst.entries) + 1)
	inst.entries = append(inst.entries, e)
}

func (inst *flowScript) call(from int, to int, key string, lane string, in uint32, out uint32) {
	inst.at(from, agentrun.Entry{Kind: agentrun.KindRequest, Key: key, Request: &agentrun.RequestMeta{Route: lane}})
	if to >= 0 {
		inst.at(to, agentrun.Entry{Kind: agentrun.KindReply, Key: key, Reply: &agentrun.ReplyMeta{InputTokens: in, OutputTokens: out}})
	}
}

func (inst *flowScript) tool(from int, to int, key string, name string, args string, result string) {
	inst.at(from, agentrun.Entry{Kind: agentrun.KindIntent, Key: key, Name: name, Arguments: args})
	if to >= 0 {
		inst.at(to, agentrun.Entry{Kind: agentrun.KindOutcome, Key: key, Body: result})
	}
}

// The flow of a conversation is read from its journal and its sub-runs'
// (ADR-0412 §SD11): a row per run, a span per model call, per round of
// tools and per wait for the person, and what each sub-run came to.
func TestTheFlowIsReadFromTheJournals(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	conv := &flowScript{t0: t0}
	// An earlier exchange, outside "since your last message".
	conv.at(-100, agentrun.Entry{Kind: agentrun.KindUser, Body: "earlier"})
	conv.call(-99, -90, "t0/1", llm.RouteNear, 100, 10)
	conv.at(0, agentrun.Entry{Kind: agentrun.KindUser, Body: "survey and check"})
	conv.call(1, 5, "t1/1", llm.RouteFar, 1000, 200)
	conv.tool(5, 9, "a1", "request_access", `{}`, "granted")
	conv.tool(9, 10, "l1", "list_windows", `{}`, "[]")
	conv.tool(10, 11, "l2", "list_windows", `{}`, "[]")
	conv.tool(11, 12, "s1", "subrun", `{"brief":"Survey window 7.\nSay what it holds.","windows":"open"}`, `{"phase":"running"}`)
	conv.tool(12, 13, "s2", "subrun", `{"kind":"verify","title":"check the totals","brief":"…"}`, `{"phase":"running"}`)
	conv.tool(13, 14, "s3", "subrun", `{"brief":"refused"}`, "error: this conversation has started 12 sub-runs, the most it may")
	conv.call(14, 20, "t1/2", llm.RouteFar, 1500, 300)
	conv.at(40, agentrun.Entry{Kind: agentrun.KindCompleted, Key: "s1", Name: "subrun", Form: subrunAnswered})
	// The wake turn the first answer started: no message of the person's.
	conv.call(41, -1, "t2/1", llm.RouteFar, 0, 0)

	work := &flowScript{t0: t0}
	work.at(12, agentrun.Entry{Kind: agentrun.KindBrief, Key: "brief"})
	work.call(12, 18, "w/1", llm.RouteNear, 400, 50)
	work.tool(18, 22, "o1", subrunOpenTool, `{"app":"notes"}`, `{"window":100}`)
	work.tool(22, 23, "o2", subrunOpenTool, `{"app":"notes"}`, "error: opened every window")
	work.call(23, 39, "w/2", llm.RouteNear, 600, 80)

	verify := &flowScript{t0: t0}
	verify.call(13, -1, "v/1", llm.RouteFar, 0, 0)

	now := t0.Add(50 * time.Second)
	children := []flowChild{{parentKey: "s1", entries: work.entries}, {parentKey: "s2", entries: verify.entries}}
	m := flowOf(conv.entries, children, true, now)

	require.Len(t, m.rows, 3, "the refused start is no row")
	assert.Equal(t, "Conversation", m.rows[0].label)
	assert.Equal(t, flowRow{label: "#1 work", key: "s1", kind: subrunKindWork, title: "Survey window 7.", form: subrunAnswered, lane: llm.RouteNear,
		rounds: 2, tokens: 1130, windows: 1, elapsed: 27 * time.Second}, m.rows[1])
	assert.Equal(t, flowRow{label: "#2 verify", key: "s2", kind: subrunKindVerify, title: "check the totals", lane: llm.RouteFar, rounds: 1,
		elapsed: 37 * time.Second}, m.rows[2])

	type span struct {
		row      int
		from, to int
		act      flowActivityE
		open     bool
	}
	var got []span
	for _, s := range m.spans {
		got = append(got, span{row: s.row, from: int(s.from.Sub(t0) / time.Second), to: int(s.to.Sub(t0) / time.Second), act: s.act, open: s.open})
	}
	assert.Equal(t, []span{
		{0, 1, 5, flowFar, false},
		{0, 5, 9, flowWaiting, false},
		{0, 9, 14, flowTools, false},
		{0, 14, 20, flowFar, false},
		{0, 41, 50, flowFar, true},
		{1, 12, 18, flowNear, false},
		{1, 18, 23, flowTools, false},
		{1, 23, 39, flowNear, false},
		{2, 13, 50, flowFar, true},
	}, got)
	assert.Equal(t, "list_windows ×2, subrun ×3", m.spans[2].note)
	assert.Equal(t, "model call 1 · 1.0k tokens in, 200 out", m.spans[0].note)
	assert.Equal(t, t0.Add(time.Second), m.from)
	assert.Equal(t, now, m.to)
	assert.Equal(t, "49s · 2 sub-runs: 1 work, 1 verify · 6 model calls (4 on the far model, 2 on the near model) · 4.1k tokens in and out", m.summary())
	assert.Equal(t, "Conversation · 49s · 3 model calls on the far model · 3.0k tokens", m.rows[0].line())
	assert.Equal(t, "#1 work · Survey window 7. · answered · 27s · 2 model calls on the near model · 1.1k tokens · 1 window opened", m.rows[1].line())
	assert.Equal(t, "#2 verify · check the totals · running · 37s · 1 model call on the far model · 0 tokens", m.rows[2].line())

	// The whole conversation counts the earlier exchange too.
	all := flowOf(conv.entries, children, false, now)
	assert.Equal(t, t0.Add(-99*time.Second), all.from)
	assert.Equal(t, 3, all.calls[llm.RouteNear])
	assert.Len(t, all.rows, 3)

	// A sub-run that ended leaves nothing open past its last entry.
	ended := flowOf(conv.entries, []flowChild{{parentKey: "s1", entries: work.entries[:len(work.entries)-1]}}, true, now)
	last := ended.spans[len(ended.spans)-1]
	assert.Equal(t, 1, last.row)
	assert.True(t, last.open)
	assert.Equal(t, t0.Add(23*time.Second), last.to, "an ended run's open call ends at its last entry, not at now")

	// The same spans as a table, for play.
	stream, err := flowArrow(m)
	require.NoError(t, err)
	assert.NotEmpty(t, stream)

	// The harness's own model call says what it is for.
	titled := &flowScript{t0: t0}
	titled.at(0, agentrun.Entry{Kind: agentrun.KindUser, Body: "hello"})
	titled.at(1, agentrun.Entry{Kind: agentrun.KindRequest, Key: "title", Request: &agentrun.RequestMeta{Route: llm.RouteNear}})
	titled.at(1, agentrun.Entry{Kind: agentrun.KindIntent, Key: "title", Name: "title"})
	titled.at(2, agentrun.Entry{Kind: agentrun.KindReply, Key: "title", Reply: &agentrun.ReplyMeta{InputTokens: 5, OutputTokens: 3}})
	named := flowOf(titled.entries, nil, true, now)
	require.Len(t, named.spans, 1, "its intent is no tool call")
	assert.Equal(t, "model call 1 · naming the conversation · 5 tokens in, 3 out", named.spans[0].note)

	// Nothing yet.
	empty := flowOf(nil, nil, true, now)
	assert.Empty(t, empty.spans)
	assert.True(t, empty.from.IsZero())
}

func TestCountsAndSpansReadAsAPersonReadsThem(t *testing.T) {
	assert.Equal(t, "812", compactCount(812))
	assert.Equal(t, "1.2k", compactCount(1234))
	assert.Equal(t, "38k", compactCount(38400))
	assert.Equal(t, "8s", humanSpan(8400*time.Millisecond))
	assert.Equal(t, "2m 10s", humanSpan(130*time.Second))
	assert.Equal(t, "1h 4m", humanSpan(64*time.Minute))
	kind, title := subrunAsked(`not json`)
	assert.Equal(t, subrunKindWork, kind)
	assert.Empty(t, title)
}

// A migration is a mark on the conversation's row, also one that was not made
// (ADR-0428 §SD7).
func TestTheFlowMarksMigrations(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	s := &flowScript{t0: t0}
	s.at(0, agentrun.Entry{Kind: agentrun.KindUser, Body: "q"})
	s.at(1, agentrun.Entry{Kind: agentrun.KindIgnorable, Name: migrationEntryName, Form: migrationFormStays,
		Body: `{"from":"far","to":"near","by":"pin:person","why":"you chose it","tier":"GREEN","failed":"its history does not fit"}`})
	s.at(10, agentrun.Entry{Kind: agentrun.KindUser, Body: "q"})
	s.at(12, agentrun.Entry{Kind: agentrun.KindIgnorable, Name: migrationEntryName, Form: migrationFormDone,
		Body: `{"from":"far","to":"near","by":"setting:far-down","why":"far was not answering","tier":"GREEN","prepared":"the history was summarised first"}`})
	s.call(13, 20, "t2/1", llm.RouteNear, 100, 10)
	m := flowOf(s.entries, nil, false, t0.Add(time.Minute))
	require.Len(t, m.marks, 2)
	assert.Equal(t, "Not migrated, far → near · you chose it · its history does not fit · TLP:GREEN", m.marks[0].line())
	assert.Equal(t, "Migrated, far → near · far was not answering · the history was summarised first · TLP:GREEN", m.marks[1].line())
	assert.Equal(t, t0.Add(time.Second), m.from, "the picture holds the marks")
	assert.Contains(t, m.summary(), "migrated once · 1 migration failed")
	stream, err := flowArrow(m)
	require.NoError(t, err)
	assert.NotEmpty(t, stream)

	last := flowOf(s.entries, nil, true, t0.Add(time.Minute))
	assert.Len(t, last.marks, 1)
	assert.NotContains(t, last.summary(), "failed")
}
