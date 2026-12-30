package appcenter

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

var textNow = time.Date(2026, 10, 29, 10, 10, 0, 0, time.UTC)

func TestWindowStanding(t *testing.T) {
	cx := &cellCtx{now: textNow, closing: map[uint64]bool{9: true}}
	for want, r := range map[string]runningRow{
		"It is closing":               {key: 9},
		"Paused for 5 min":            {key: 1, pausedSince: "2026-10-29T10:05:00Z"},
		"It has not been drawn":       {key: 1},
		"Slow: one in twenty":         {key: 1, sampled: true, p50Us: 2000, p95Us: slowFrameUs},
		"Not slow: drawing it typica": {key: 1, sampled: true, p50Us: 2000, p95Us: slowFrameUs - 1},
	} {
		assert.Contains(t, windowStanding(&r, cx), want)
	}
}

func TestServiceStanding(t *testing.T) {
	w, f, tk := runningFixture()
	v := assembleRunning(&w, &f, &tk)
	for want, r := range map[string]serviceRow{
		"Running for 10 min: Chat needs it.":                    {state: svcRunning, startedAt: "2026-10-29T10:00:00Z", claims: []string{"window:2"}},
		"the host stops it in 40 s.":                            {state: svcRunning, lingerUntil: "2026-10-29T10:10:40Z"},
		"This host is set not to run it":                        {state: "not_selected", denied: true},
		"It has not run in this process":                        {state: "not_selected"},
		"The last run failed after ending 10 min.":              {state: svcFailed, runs: 1, stoppedAt: "2026-10-29T10:00:00Z"},
		"Stopped 10 min ago (asked). A start, or a window that": {state: "stopped", runs: 1, stopReason: "asked", stoppedAt: "2026-10-29T10:00:00Z"},
	} {
		assert.Contains(t, serviceStanding(&r, &v, textNow), want)
	}
}

// Every section says what it holds or why it holds nothing, before and
// after its read, and a section with rows has a cell for each.
func TestPageTabsNameEverySection(t *testing.T) {
	p := page{appId: "x/apps/play"}
	p.runs.cols = runCols{RunId: []string{"r"}, InstanceKey: []uint64{1}, StartedMs: []int64{1000}, StoppedMs: []int64{0}, StopReason: []string{""}, RunSeenMs: []int64{0}}
	p.runs.state = lensStateOk
	p.logs.state, p.logs.note = lensStateRefused, "unknown keelson table"
	p.audit.state = lensStateOk
	g := global{}
	seen := map[string]section{}
	for _, tab := range buildTabs(&g, &p, "") {
		assert.NotEmpty(t, tab.title)
		for _, s := range tab.sections {
			assert.NotEmpty(t, s.title, s.key)
			assert.Equal(t, s.why == "", s.n > 0, "%s: rows or a reason", s.key)
			for _, col := range s.cols {
				for j := range s.n {
					_ = col.cell(&j, &cellCtx{now: textNow})
				}
			}
			seen[s.key] = s
		}
	}
	for _, key := range append([]string{secFrames}, playSections...) {
		require.Contains(t, seen, key, "a section on no tab")
	}
	assert.Equal(t, "1 session in 1 process; 1 without a recorded close, open still or ended with its process.", seen[secRuns].summary)
	assert.Equal(t, "This host does not serve it.", seen[secLogs].why)
	assert.Equal(t, "It made no recorded request in the last 30 days.", seen[secAudit].why)
	assert.Equal(t, "Reading…", seen[secState].why)
}

func useRow(edit func(u *useCols)) (u useCols) {
	u = useCols{Windows: []uint64{0}, Unrecorded: []uint64{0}, TestWindows: []uint64{0}, PersonWindows: []uint64{0}, PersonMs: []int64{0},
		PersonRuns: []uint64{0}, PersonLastMs: []int64{0}, AgentWindows: []uint64{0}, AgentOpened: []uint64{0}, AgentCalls: []uint64{0},
		AgentUndone: []uint64{0}, AgentTasks: []uint64{0}, AgentLastMs: []int64{0}}
	edit(&u)
	return
}

// The page says who used the app, and does not take a window without a
// record, or a test run's, for one nobody or somebody used.
func TestWhoUsedTheApp(t *testing.T) {
	ago := func(d time.Duration) int64 { return textNow.Add(-d).UnixMilli() }
	both := useRow(func(u *useCols) {
		u.Windows[0], u.TestWindows[0], u.Unrecorded[0] = 7, 30, 1
		u.PersonWindows[0], u.PersonMs[0], u.PersonRuns[0], u.PersonLastMs[0] = 5, 720_000, 9, ago(2*time.Hour)
		u.AgentWindows[0], u.AgentOpened[0], u.AgentCalls[0], u.AgentUndone[0], u.AgentTasks[0], u.AgentLastMs[0] = 2, 1, 40, 3, 4, ago(time.Hour)
	})
	assert.Equal(t, "opened 7 times in the last 30 days (and 30 by test runs) · a person used it for 12 min, last 2 h ago · agents called it 40 times, last 1 h ago",
		strings.Join(useStanding(&both, textNow), " · "))
	lines := useLines(&both)
	require.Len(t, lines, 4)
	assert.Equal(t, "gave it input for 12 min, ran 9 commands", lines[0].did)
	assert.Equal(t, "opened 1 window, made 40 calls, 3 not carried out", lines[1].did)
	assert.EqualValues(t, 4, lines[1].tasks)
	assert.Equal(t, []string{"a person", "agents", "not known", "test runs"}, []string{lines[0].who, lines[1].who, lines[2].who, lines[3].who})

	for want, u := range map[string]useCols{
		"not used in the last 30 days": {},
		"opened 2 times in the last 30 days · no person used it · no agent used it": useRow(func(u *useCols) { u.Windows[0] = 2 }),
		"opened 2 times in the last 30 days · no agent used it":                     useRow(func(u *useCols) { u.Windows[0], u.Unrecorded[0] = 2, 1 }),
		"not opened in the last 30 days (and 3 by test runs) · no agent used it":    useRow(func(u *useCols) { u.TestWindows[0] = 3 }),
		"not opened in the last 30 days · agents called it 1 time, last 1 h ago": useRow(func(u *useCols) {
			u.AgentCalls[0], u.AgentTasks[0], u.AgentLastMs[0] = 1, 1, ago(time.Hour)
		}),
	} {
		assert.Equal(t, want, strings.Join(useStanding(&u, textNow), " · "))
	}

	var p page
	p.use.state, p.use.cols = lensStateOk, useRow(func(u *useCols) { u.Windows[0] = 2 })
	assert.Equal(t, "Its windows were opened in the last 30 days, and neither a person nor an agent used one.", useSection(&p).why)
	p.use.cols = both
	assert.Equal(t, "7 windows opened in the last 30 days, besides 30 of test runs.", useSection(&p).summary)

	p.commands.state = lensStateOk
	assert.NotEmpty(t, commandsSection(&p).why)
	p.commands.cols = commandCols{Operation: []string{"run", "query"}, Effect: []string{"run", ""}, PersonRuns: []uint64{3, 0}, PersonWindows: []uint64{1, 0},
		AgentCalls: []uint64{2, 5}, AgentUndone: []uint64{1, 0}, AgentTasks: []uint64{1, 1}, AgentLastMs: []int64{ago(time.Hour), ago(time.Hour)}}
	assert.Equal(t, "2 operations: 1 used by the person, 2 by agents, 1 by both.", commandsSection(&p).summary)
}

// A verb that does not apply says why, whichever way it is reached.
func TestVerbsSayWhyTheyDoNotApply(t *testing.T) {
	inst := newApp()
	inst.selfKey = 3
	w, f, tk := runningFixture()
	v := assembleRunning(&w, &f, &tk)
	_, why := inst.whyNoWindowVerb(&v, true)
	assert.Equal(t, whyNoSelection, why)
	inst.runSel = runSelection{kind: selService, id: "x"}
	_, why = inst.whyNoWindowVerb(&v, true)
	assert.Equal(t, whyNotWindow, why)
	_, verbs := inst.serviceVerbsFor(&v)
	assert.Equal(t, whyGone, verbs.start)
	inst.runSel = runSelection{kind: selWindow, key: 77}
	_, why = inst.whyNoWindowVerb(&v, true)
	assert.Equal(t, whyGone, why)

	SetHost(&fakeHost{})
	t.Cleanup(func() { SetHost(nil) })
	inst.runSel.key = 3
	_, why = inst.whyNoWindowVerb(&v, true)
	assert.Equal(t, whySelf, why, "this window is never paused from here")
	_, why = inst.whyNoWindowVerb(&v, false)
	assert.Empty(t, why, "it can close itself")
}

// A column is fitted again when a text outgrows it, and not when one shrinks.
func TestRefitFollowsLongerTexts(t *testing.T) {
	var f columnFit
	rows := []string{"9 s", "a task"}
	cols := []gridColumn[string]{{cell: func(r *string, _ *cellCtx) recordtable.Cell { return textCell(*r) }}}
	assert.True(t, refit(&f, cols, rows, nil, nil), "the first rows")
	assert.False(t, refit(&f, cols, rows, nil, nil))
	assert.False(t, refit(&f, cols, rows, []int64{0}, nil), "a filter leaves shorter texts")
	rows[0] = "12 s, a task"
	assert.True(t, refit(&f, cols, rows, []int64{0, 1}, nil))
	rows[0] = strings.Repeat("x", recordtable.FitMaxRunes)
	assert.True(t, refit(&f, cols, rows, nil, nil))
	rows[0] += "more"
	assert.False(t, refit(&f, cols, rows, nil, nil), "past what the grid measures")
}
