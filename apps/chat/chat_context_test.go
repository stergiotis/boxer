package chat

import (
	"encoding/json/v2"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/adhocdata"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
)

// TestContextHistoryTracksCallsSawtoothAndCompactionEvents verifies that
// contextHistoryOf extracts main calls, excludes side calls (title and
// summariser), groups superseded edits, distinguishes elide turn/round cuts
// and multi-part summaries, tracks recalls, refusals, failures, migrations,
// and computes the uncompacted counterfactual.
func TestContextHistoryTracksCallsSawtoothAndCompactionEvents(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	s := &flowScript{t0: t0}

	// Head section + tools + initial snapshot note.
	s.at(0, agentrun.Entry{Kind: agentrun.KindSection, Name: "base", Body: strings.Repeat("s", 1600)})
	s.at(0, agentrun.Entry{Kind: agentrun.KindTools, Tools: &agentrun.ToolCatalog{Names: []string{"list_windows", "recall"}}})
	s.at(1, agentrun.Entry{Kind: agentrun.KindNote, Name: "apps", Form: agentrun.FormSnapshot, Body: strings.Repeat("n", 800), Turn: "t1"})

	// Turn 1: user message + call 1 + two large tool results + title side call.
	s.at(2, agentrun.Entry{Kind: agentrun.KindUser, Role: projection.RoleUser, Body: "first question", Turn: "t1"})
	s.at(3, agentrun.Entry{Kind: agentrun.KindRequest, Key: "t1#0", Turn: "t1", Request: &agentrun.RequestMeta{Route: llm.RouteNear, Round: 0, Messages: 2, Tools: 2}})
	s.at(5, agentrun.Entry{Kind: agentrun.KindReply, Key: "t1#0", Role: projection.RoleAssistant, Turn: "t1", Body: "calling tools",
		Calls: `[{"Id":"tc1","Name":"get_state"},{"Id":"tc2","Name":"get_state"}]`,
		Reply: &agentrun.ReplyMeta{CallId: "c1", InputTokens: 2000, OutputTokens: 120}})
	s.at(6, agentrun.Entry{Kind: agentrun.KindIntent, Key: "t1/tc1", Name: "get_state", Turn: "t1"})
	s.at(7, agentrun.Entry{Kind: agentrun.KindOutcome, Key: "t1/tc1", Name: "tc1", Role: projection.RoleTool, Turn: "t1", Body: strings.Repeat("A", 8000)})
	toolOrd1 := uint32(len(s.entries))
	s.at(8, agentrun.Entry{Kind: agentrun.KindIntent, Key: "t1/tc2", Name: "get_state", Turn: "t1"})
	s.at(9, agentrun.Entry{Kind: agentrun.KindOutcome, Key: "t1/tc2", Name: "tc2", Role: projection.RoleTool, Turn: "t1", Body: strings.Repeat("B", 8000)})
	toolOrd2 := uint32(len(s.entries))

	// Title side call: must not appear as a conversation call.
	s.at(10, agentrun.Entry{Kind: agentrun.KindIntent, Key: "title#1", Name: "title", Turn: "t1"})
	s.at(10, agentrun.Entry{Kind: agentrun.KindRequest, Key: "title#1", Turn: "t1", Request: &agentrun.RequestMeta{Route: llm.RouteNear}})
	s.at(11, agentrun.Entry{Kind: agentrun.KindOutcome, Key: "title#1", Turn: "t1", Body: "A Title", Reply: &agentrun.ReplyMeta{CallId: "ct", InputTokens: 50, OutputTokens: 5}})

	// Superseded batch (two consecutive edits in one batch) before call 2.
	s.at(12, agentrun.Entry{Kind: agentrun.KindEdit, Target: toolOrd1, Form: formSupersede, Body: "[stub 1]", Turn: "t1"})
	s.at(12, agentrun.Entry{Kind: agentrun.KindEdit, Target: toolOrd2, Form: formSupersede, Body: "[stub 2]", Turn: "t1"})
	s.at(13, agentrun.Entry{Kind: agentrun.KindRequest, Key: "t1#1", Turn: "t1", Request: &agentrun.RequestMeta{Route: llm.RouteNear, Round: 1, Messages: 5, Tools: 2}})
	s.at(15, agentrun.Entry{Kind: agentrun.KindReply, Key: "t1#1", Role: projection.RoleAssistant, Turn: "t1", Body: strings.Repeat("r", 4000),
		Reply: &agentrun.ReplyMeta{CallId: "c2", InputTokens: 2500, OutputTokens: 1000}})
	replyOrd2 := uint32(len(s.entries))

	// Turn 2: user message + elide (turn cut) + re-told snapshot note + call 3 + recall!
	s.at(20, agentrun.Entry{Kind: agentrun.KindUser, Role: projection.RoleUser, Body: "second question " + strings.Repeat("q", 2000), Turn: "t2"})
	userOrd2 := uint32(len(s.entries))
	s.at(21, agentrun.Entry{Kind: agentrun.KindCompact, Form: projection.FormElide, Target: userOrd2, From: 0, Body: "elided turn 1", Turn: "t2"})
	s.at(21, agentrun.Entry{Kind: agentrun.KindNote, Name: "apps", Form: agentrun.FormSnapshot, Body: strings.Repeat("n", 800), Turn: "t2"})
	s.at(22, agentrun.Entry{Kind: agentrun.KindRequest, Key: "t2#0", Turn: "t2", Request: &agentrun.RequestMeta{Route: llm.RouteNear, Round: 0, Messages: 4, Tools: 2}})
	s.at(25, agentrun.Entry{Kind: agentrun.KindReply, Key: "t2#0", Role: projection.RoleAssistant, Turn: "t2", Body: "let me recall",
		Calls: `[{"Id":"rc1","Name":"recall"}]`,
		Reply: &agentrun.ReplyMeta{CallId: "c3", InputTokens: 2100, OutputTokens: 40}})
	s.at(26, agentrun.Entry{Kind: agentrun.KindIntent, Key: "t2/rc1", Name: "recall", Arguments: `{"ordinal":` + strconv.FormatUint(uint64(toolOrd1), 10) + `}`, Turn: "t2"})
	s.at(27, agentrun.Entry{Kind: agentrun.KindOutcome, Key: "t2/rc1", Name: "rc1", Role: projection.RoleTool, Turn: "t2", Body: strings.Repeat("A", 8000)})

	// Elide (round cut, targeting a KindReply) before call 4.
	s.at(28, agentrun.Entry{Kind: agentrun.KindCompact, Form: projection.FormElide, Target: replyOrd2, From: userOrd2, Body: "elided round", Turn: "t2"})
	s.at(29, agentrun.Entry{Kind: agentrun.KindRequest, Key: "t2#1", Turn: "t2", Request: &agentrun.RequestMeta{Route: llm.RouteNear, Round: 1, Messages: 4, Tools: 2}})
	s.at(32, agentrun.Entry{Kind: agentrun.KindReply, Key: "t2#1", Role: projection.RoleAssistant, Turn: "t2", Body: "done turn 2",
		Reply: &agentrun.ReplyMeta{CallId: "c4", InputTokens: 2400, OutputTokens: 80}})

	// Turn 3: refused compaction, then multi-part summary + lane migration to far before call 5.
	s.at(40, agentrun.Entry{Kind: agentrun.KindUser, Role: projection.RoleUser, Body: "third question", Turn: "t3"})
	userOrd3 := uint32(len(s.entries))
	s.at(41, agentrun.Entry{Kind: agentrun.KindIgnorable, Name: compactNoteName, Form: compactNoteRefused, Body: "no cut fits", Turn: "t3"})
	s.at(42, agentrun.Entry{Kind: agentrun.KindIgnorable, Name: compactNoteName, Form: compactNoteFailed, Body: "upstream 503", Turn: "t3"})

	// Two-part summariser calls before summary compact entry.
	sumKey1 := "compact#" + strconv.FormatUint(uint64(userOrd3), 10) + "/1"
	sumKey2 := "compact#" + strconv.FormatUint(uint64(userOrd3), 10) + "/2"
	s.at(43, agentrun.Entry{Kind: agentrun.KindIntent, Key: sumKey1, Name: "summarise", Compact: &agentrun.CompactIntent{Cut: userOrd3, From: replyOrd2, Span: 4}, Turn: "t3"})
	s.at(43, agentrun.Entry{Kind: agentrun.KindRequest, Key: sumKey1, Turn: "t3", Request: &agentrun.RequestMeta{Route: llm.RouteNear}})
	s.at(44, agentrun.Entry{Kind: agentrun.KindOutcome, Key: sumKey1, Turn: "t3", Body: "part 1", Reply: &agentrun.ReplyMeta{CallId: "s1", InputTokens: 6000, OutputTokens: 300}})
	s.at(45, agentrun.Entry{Kind: agentrun.KindIntent, Key: sumKey2, Name: "summarise", Compact: &agentrun.CompactIntent{Cut: userOrd3, From: replyOrd2, Span: 4}, Turn: "t3"})
	s.at(45, agentrun.Entry{Kind: agentrun.KindRequest, Key: sumKey2, Turn: "t3", Request: &agentrun.RequestMeta{Route: llm.RouteNear}})
	s.at(46, agentrun.Entry{Kind: agentrun.KindOutcome, Key: sumKey2, Turn: "t3", Body: "part 2", Reply: &agentrun.ReplyMeta{CallId: "s2", InputTokens: 5000, OutputTokens: 250}})
	s.at(47, agentrun.Entry{Kind: agentrun.KindCompact, Form: projection.FormSummary, Target: userOrd3, From: replyOrd2, Body: "SUMMARY", Turn: "t3"})

	migBody, err := json.Marshal(migration{From: llm.RouteNear, To: llm.RouteFar, Why: "you chose it"})
	require.NoError(t, err)
	s.at(48, agentrun.Entry{Kind: agentrun.KindIgnorable, Name: migrationEntryName, Form: migrationFormDone, Body: string(migBody), Turn: "t3"})

	s.at(49, agentrun.Entry{Kind: agentrun.KindRequest, Key: "t3#0", Turn: "t3", Request: &agentrun.RequestMeta{Route: llm.RouteFar, Round: 0, Messages: 3, Tools: 2}})
	s.at(52, agentrun.Entry{Kind: agentrun.KindReply, Key: "t3#0", Role: projection.RoleAssistant, Turn: "t3", Body: "answered on far",
		Reply: &agentrun.ReplyMeta{CallId: "c5", InputTokens: 1800, OutputTokens: 60}})

	spec := contextSpec{
		profile:      defaultProfile(),
		defaultLimit: 32000,
		laneLimits:   map[string]int32{llm.RouteNear: 32000, llm.RouteFar: 200000},
	}
	m := contextHistoryOf(s.entries, spec, t0.Add(time.Minute))

	// Side calls (title + 2 summariser parts) must be excluded from main calls.
	require.Len(t, m.calls, 5)
	assert.Equal(t, 5, m.reportedN)
	assert.Equal(t, 1, m.supersedes)
	assert.Equal(t, 2, m.elides)
	assert.Equal(t, 1, m.elideRounds)
	assert.Equal(t, 1, m.summaries)
	assert.Equal(t, 1, m.recalls)
	assert.Equal(t, 1, m.refused)
	assert.Equal(t, 1, m.failed)
	assert.Equal(t, 1, m.migrations)
	assert.True(t, m.hasCompactions())
	assert.True(t, m.hasLimit)
	assert.False(t, m.limitConstant, "migrating from 32k near to 200k far steps the limit")
	assert.Equal(t, int64(32000), m.calls[0].limit)
	assert.Equal(t, int64(200000), m.calls[4].limit)

	// Uncompacted counterfactual at call 5 must be strictly higher than compacted size.
	assert.Greater(t, m.calls[4].uncompacted, m.calls[4].estimated)

	// Verify event kinds, reduction drops, and summariser cost aggregation.
	var kinds []contextEventKindE
	var sumEv contextEvent
	var supEv contextEvent
	for _, ev := range m.events {
		kinds = append(kinds, ev.kind)
		if ev.kind == ctxEventSummary {
			sumEv = ev
		}
		if ev.kind == ctxEventSupersede {
			supEv = ev
		}
	}
	assert.Equal(t, []contextEventKindE{
		ctxEventSupersede,
		ctxEventElideTurn,
		ctxEventRecall,
		ctxEventElideRound,
		ctxEventRefused,
		ctxEventFailed,
		ctxEventSummary,
		ctxEventMigration,
	}, kinds)

	assert.Equal(t, 2, supEv.count, "consecutive supersede edits merge into one batch")
	assert.Greater(t, supEv.before, supEv.after, "superseded batch reduces context")
	assert.Equal(t, 2, sumEv.count, "two-part summary counts both parts")
	assert.Equal(t, int64(11000), sumEv.summaryIn)
	assert.Equal(t, int64(550), sumEv.summaryOut)
	assert.Contains(t, sumEv.line(7), "2 parts")
	assert.Contains(t, sumEv.tooltip(7), "summariser: 11.0k in, 550 out")

	// Sawtooth series has more vertices than calls (pre- and post-compaction peaks/drops).
	assert.Greater(t, len(m.byCall.estXs), len(m.calls))
	assert.Len(t, m.byCall.repXs, 5)
	assert.Len(t, m.byCall.elideXs, 2)
	assert.Len(t, m.byCall.summaryXs, 1)
	assert.Len(t, m.byCall.supersedeXs, 1)
	assert.Len(t, m.byCall.recallXs, 1)
	assert.Len(t, m.byCall.alertXs, 2)

	// Headline and call tooltips are populated and human-readable.
	headline := m.summary()
	assert.Contains(t, headline, "5 model calls")
	assert.Contains(t, headline, "3 compactions (2 elide, 1 summary)")
	assert.Contains(t, headline, "1 superseded batch")
	assert.Contains(t, headline, "1 refused")
	assert.Contains(t, headline, "1 failed")
	assert.Contains(t, headline, "1 recall")
	assert.Contains(t, m.calls[4].tooltip(), "Call 5 (turn 3, round 1)")
	assert.Contains(t, m.calls[4].tooltip(), "Without compaction:")
}

// TestContextHistoryOverRealCompactedSession drives real turns through App
// until compaction fires, then verifies contextHistoryOf matches the sawtooth.
func TestContextHistoryOverRealCompactedSession(t *testing.T) {
	p := defaultProfile()
	p.CompactTargetPercent = 50
	setProfileForTest(t, p)

	model := &sizedModel{answerBytes: 16000}
	inst := appOver(t, model, agentrun.NewMemStore())
	inst.coord.setRoute("", true, compactContext)

	for _, q := range []string{"q1", "q2", "q3", "q4", "q5"} {
		require.True(t, inst.startTurn(q))
		drainUntil(t, inst)
	}
	w := inst.coord.journalNow()
	require.NotNil(t, w)

	es, spec := inst.coord.contextSource(compactContext)
	m := contextHistoryOf(es, spec, time.Now())

	require.Len(t, m.calls, 5, "five main conversation calls (summariser calls excluded)")
	require.GreaterOrEqual(t, m.summaries, 1, "at least one summary compaction fired")
	assert.True(t, m.hasLimit)
	assert.True(t, m.limitConstant)
	assert.Equal(t, int64(compactContext), m.lastLimit)

	var firstSummary *contextEvent
	for i := range m.events {
		if m.events[i].kind == ctxEventSummary {
			firstSummary = &m.events[i]
			break
		}
	}
	require.NotNil(t, firstSummary)
	assert.GreaterOrEqual(t, firstSummary.before, m.calls[firstSummary.beforeCall-1].trigger, "pre-compaction peak reached the trigger")
	assert.Less(t, firstSummary.after, firstSummary.before, "compaction dropped context size")
	assert.Greater(t, firstSummary.summaryIn, int64(0), "summariser cost recorded")
	assert.Greater(t, m.calls[len(m.calls)-1].uncompacted, m.calls[len(m.calls)-1].promptTokens, "uncompacted counterfactual exceeds compacted prompt")
}

// TestContextArrowPassesPublishGate verifies the chat_context Arrow schema and
// IPC encoding pass adhocdata's publish contract.
func TestContextArrowPassesPublishGate(t *testing.T) {
	_, err := adhocdata.StructureFor(contextSchema)
	require.NoError(t, err)

	t0 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	s := &flowScript{t0: t0}
	s.at(0, agentrun.Entry{Kind: agentrun.KindUser, Role: projection.RoleUser, Body: "hello", Turn: "t1"})
	s.at(1, agentrun.Entry{Kind: agentrun.KindRequest, Key: "t1#0", Turn: "t1", Request: &agentrun.RequestMeta{Route: llm.RouteNear, Round: 0, Messages: 1}})
	s.at(2, agentrun.Entry{Kind: agentrun.KindReply, Key: "t1#0", Role: projection.RoleAssistant, Turn: "t1", Body: "world",
		Reply: &agentrun.ReplyMeta{CallId: "c1", InputTokens: 1200, OutputTokens: 50}})
	s.at(3, agentrun.Entry{Kind: agentrun.KindCompact, Form: projection.FormElide, Target: 1, From: 0, Body: "elided", Turn: "t2"})
	s.at(4, agentrun.Entry{Kind: agentrun.KindRequest, Key: "t2#0", Turn: "t2", Request: &agentrun.RequestMeta{Route: llm.RouteNear, Round: 0, Messages: 2}})
	s.at(5, agentrun.Entry{Kind: agentrun.KindReply, Key: "t2#0", Role: projection.RoleAssistant, Turn: "t2", Body: "again",
		Reply: &agentrun.ReplyMeta{CallId: "c2", InputTokens: 900, OutputTokens: 40}})

	m := contextHistoryOf(s.entries, contextSpec{profile: defaultProfile(), defaultLimit: 16384}, t0.Add(time.Minute))
	stream, err := contextArrow(m)
	require.NoError(t, err)
	rec := decodeStream(t, stream)
	assert.Equal(t, int64(3), rec.NumRows(), "2 calls + 1 elide event")
	assert.Equal(t, "kind", rec.ColumnName(1))
	assert.Equal(t, "prompt_tokens", rec.ColumnName(8))
	assert.Equal(t, "uncompacted_tokens", rec.ColumnName(13))
}

// TestPaintContextPlotDetached exercises paintContextPlot across call/time
// modes, single-call sessions, unknown context sizes, and migrated sessions.
func TestPaintContextPlotDetached(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)

	// Single call with unknown context size.
	single := &flowScript{t0: t0}
	single.at(0, agentrun.Entry{Kind: agentrun.KindUser, Role: projection.RoleUser, Body: "hi", Turn: "t1"})
	single.at(1, agentrun.Entry{Kind: agentrun.KindRequest, Key: "t1#0", Turn: "t1", Request: &agentrun.RequestMeta{Round: 0, Messages: 1}})
	single.at(2, agentrun.Entry{Kind: agentrun.KindReply, Key: "t1#0", Role: projection.RoleAssistant, Turn: "t1", Body: "ok",
		Reply: &agentrun.ReplyMeta{CallId: "c1", InputTokens: 400, OutputTokens: 20}})
	mSingle := contextHistoryOf(single.entries, contextSpec{profile: defaultProfile()}, t0.Add(time.Second))
	for _, byTime := range []bool{false, true} {
		p := implot.NewDetached()
		paintContextPlot(p, mSingle, byTime, false, true)
	}

	// Compacted multi-lane session with every marker kind.
	compacted := &flowScript{t0: t0}
	compacted.at(0, agentrun.Entry{Kind: agentrun.KindSection, Name: "base", Body: strings.Repeat("x", 800)})
	compacted.at(1, agentrun.Entry{Kind: agentrun.KindUser, Role: projection.RoleUser, Body: "q1", Turn: "t1"})
	compacted.at(2, agentrun.Entry{Kind: agentrun.KindRequest, Key: "t1#0", Turn: "t1", Request: &agentrun.RequestMeta{Route: llm.RouteNear, Round: 0}})
	compacted.at(4, agentrun.Entry{Kind: agentrun.KindReply, Key: "t1#0", Role: projection.RoleAssistant, Turn: "t1", Body: strings.Repeat("a", 8000),
		Reply: &agentrun.ReplyMeta{CallId: "c1", InputTokens: 12000, OutputTokens: 2000}})
	compacted.at(5, agentrun.Entry{Kind: agentrun.KindCompact, Form: projection.FormElide, Target: 2, From: 0, Body: "elided", Turn: "t2"})
	compacted.at(6, agentrun.Entry{Kind: agentrun.KindRequest, Key: "t2#0", Turn: "t2", Request: &agentrun.RequestMeta{Route: llm.RouteFar, Round: 0}})
	compacted.at(8, agentrun.Entry{Kind: agentrun.KindReply, Key: "t2#0", Role: projection.RoleAssistant, Turn: "t2", Body: "done",
		Reply: &agentrun.ReplyMeta{CallId: "c2", InputTokens: 6000, OutputTokens: 100}})
	mComp := contextHistoryOf(compacted.entries, contextSpec{
		profile:      defaultProfile(),
		defaultLimit: 16384,
		laneLimits:   map[string]int32{llm.RouteNear: 16384, llm.RouteFar: 65536},
	}, t0.Add(10*time.Second))
	for _, byTime := range []bool{false, true} {
		for _, uncomp := range []bool{false, true} {
			p := implot.NewDetached()
			paintContextPlot(p, mComp, byTime, uncomp, true)
		}
	}
}

// TestRenderContextPlotInAnalyticsTab draws the Analytics tab under the
// discard channel across empty, compacted, over-time, uncompacted, and folded
// (>6 events) states to guard widget ID scopes and implot emission.
func TestRenderContextPlotInAnalyticsTab(t *testing.T) {
	t.Cleanup(egui2test.Install())
	inst := newApp()
	inst.model, inst.answered = llm.Description{Configured: true, Model: "scripted", EndpointHost: "localhost", Local: true, ContextTokens: 32000}, true
	inst.coord = newCoordinator(nil, nil, inst.conv.id)
	inst.turnChip = inst.newTurnChip()
	inst.setView(tabAnalytics, true)

	frame := func() {
		inst.render()
		c.CurrentApplicationState.StateManager.ScriptReset()
	}

	// Empty session state.
	frame()

	// Populated compacted session with 8 events (> contextInlineEvents) to
	// exercise inline list + collapsing header + every marker and threshold.
	t0 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	s := &flowScript{t0: t0}
	s.at(0, agentrun.Entry{Kind: agentrun.KindSection, Name: "base", Body: strings.Repeat("s", 1600)})
	for turn := 1; turn <= 8; turn++ {
		tid := "t" + strconv.Itoa(turn)
		s.at(turn*10, agentrun.Entry{Kind: agentrun.KindUser, Role: projection.RoleUser, Body: "q " + tid, Turn: tid})
		userOrd := uint32(len(s.entries))
		if turn > 1 {
			form := projection.FormElide
			if turn%3 == 0 {
				form = projection.FormSummary
			}
			s.at(turn*10+1, agentrun.Entry{Kind: agentrun.KindCompact, Form: form, Target: userOrd, From: 0, Body: "compacted", Turn: tid})
		}
		key := tid + "#0"
		s.at(turn*10+2, agentrun.Entry{Kind: agentrun.KindRequest, Key: key, Turn: tid, Request: &agentrun.RequestMeta{Route: llm.RouteNear, Round: 0, Messages: 4, Tools: 2}})
		s.at(turn*10+5, agentrun.Entry{Kind: agentrun.KindReply, Key: key, Role: projection.RoleAssistant, Turn: tid, Body: strings.Repeat("a", 4000),
			Reply: &agentrun.ReplyMeta{CallId: "c" + strconv.Itoa(turn), InputTokens: uint32(10000 + turn*1500), OutputTokens: 300}})
		if turn == 4 {
			s.at(turn*10+6, agentrun.Entry{Kind: agentrun.KindIntent, Key: tid + "/r1", Name: "recall", Arguments: `{"ordinal":2}`, Turn: tid})
		}
	}
	m := contextHistoryOf(s.entries, contextSpec{profile: defaultProfile(), defaultLimit: 32000}, t0.Add(2*time.Minute))
	require.Greater(t, len(m.events), contextInlineEvents)

	// Seed the view with m directly (matching inst.conv.id and entries=0 so
	// refreshContext treats it as fresh during synchronous frame rendering).
	inst.ctxView.conv = inst.conv.id
	inst.ctxView.defaultLimit = 32000
	inst.ctxView.model = m

	for _, byTime := range []bool{false, true} {
		for _, uncomp := range []bool{false, true} {
			inst.ctxView.byTime = byTime
			inst.ctxView.showUncompacted = uncomp
			inst.ctxView.fitNext = [2]bool{true, true}
			frame()
			frame()
		}
	}
}
