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
