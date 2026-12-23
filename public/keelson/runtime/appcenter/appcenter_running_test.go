package appcenter

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/help/search"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/recordtable"
)

// runningFixture is two open windows (keys 1 and 2), the loop, and four
// tasks: two of window 1's, one of a closed window 7's and one of a runtime
// service's.
func runningFixture() (w windowCols, f frameCols, t runTaskCols) {
	w = windowCols{Key: []int64{1, 2, 3}, AppId: []string{"a/play", "a/chat", "a/idle"}, Display: []string{"Play", "", "Idle"},
		Title: []string{"SQL", "Chat", "Idle"}, Kind: []string{"app", "app", "app"}, Active: []bool{false, true, false},
		AgentTasks: [][]string{nil, {"task-1"}, nil}}
	f = frameCols{Scope: []string{"loop", "window", "window", "window"}, InstanceKey: []uint64{0, 1, 2, 3},
		Samples: []int64{100, 50, 50, 0}, P50Us: []int64{16000, 900, 3000, 0}, P95Us: []int64{17000, 1200, 9000, 0},
		MessagesMean: []float64{0, 100, 300, 0}}
	t = runTaskCols{Title: []string{"run the query", "service", "publish", "run the write"},
		Kind: []string{"play.query", "svc", "play.publish", "play.write"}, State: []string{"running", "running", "running", "cancelling"},
		OwnerAppId: []string{"a/play", "", "a/play", "a/play"}, OwnerInstanceKey: []uint64{1, 0, 1, 7},
		CreatedAt: []string{"2026-10-29T10:00:00Z", "2026-10-29T10:00:01Z", "2026-10-29T10:00:02Z", "2026-10-29T10:00:03Z"}}
	return
}

func TestAssembleRunning(t *testing.T) {
	w, f, tk := runningFixture()
	v := assembleRunning(&w, &f, &tk)
	assert.EqualValues(t, 16000, v.loopP50Us)
	require.Len(t, v.rows, 3)
	keys := []uint64{v.rows[0].key, v.rows[1].key, v.rows[2].key}
	assert.Equal(t, []uint64{2, 1, 3}, keys, "slowest p95 first, a window with no frames last")

	chat, play, idle := v.rows[0], v.rows[1], v.rows[2]
	assert.True(t, chat.sampled)
	assert.EqualValues(t, 9000, chat.p95Us)
	assert.True(t, chat.active)
	assert.Equal(t, []string{"task-1"}, chat.agentTasks)
	assert.Equal(t, 0, chat.tasks)
	assert.Equal(t, "chat", rowName(&chat), "no display name: the id's leaf")
	assert.Equal(t, 2, play.tasks)
	assert.Equal(t, "run the query", play.oldestTitle, "the oldest task is the first to start")
	assert.False(t, idle.sampled)
	assert.EqualValues(t, 0, idle.p95Us)

	require.Len(t, v.unowned, 2)
	assert.EqualValues(t, 0, v.unowned[0].ownerKey, "a runtime service's task")
	assert.EqualValues(t, 7, v.unowned[1].ownerKey, "a closed window's work still finishing")
	assert.Equal(t, "cancelling", v.unowned[1].state)

	empty := assembleRunning(&windowCols{}, &frameCols{}, &runTaskCols{})
	assert.Empty(t, empty.rows)
	assert.Empty(t, empty.unowned)
}

func batteryOf(text string) *search.Battery {
	b := search.ParseQuery(text)
	return &b
}

func TestAgeOf(t *testing.T) {
	now := time.Date(2026, 10, 29, 10, 1, 30, 500, time.UTC)
	assert.Equal(t, "1 min", ageOf("2026-10-29T10:00:00Z", now))
	assert.Equal(t, "under 1 s", ageOf("2026-10-29T10:02:00Z", now), "a clock that is behind")
	assert.Equal(t, "", ageOf("not a time", now))
}

// The running tab's tables are read while it is shown, and only then.
func TestRefreshReadsRunningOnlyWhileShown(t *testing.T) {
	w, f, tk := runningFixture()
	fx := &fixtureReader{answers: map[string]func(dst any){
		tableWindows: func(dst any) {
			// The page asks the same table for the app's own windows.
			if d, ok := dst.(*windowCols); ok {
				*d = w
			}
		},
		// frame_times answers the page's read and the Running tab's alike.
		tableFrameTimes: func(dst any) { *dst.(*frameCols) = f },
		tableTasks: func(dst any) {
			switch d := dst.(type) {
			case *runTaskCols:
				*d = tk
			case *taskCols:
				*d = taskCols{}
			}
		},
	}}
	inst := newApp()
	inst.reader = fx
	inst.appCtx, inst.cancelApp = context.WithCancel(context.Background())
	defer inst.cancelApp()

	inst.refresh()
	snap := inst.snapshot()
	assert.False(t, snap.running.read.IsZero())
	assert.Equal(t, lensStateOk, snap.running.windows.state)
	assert.Len(t, snap.running.view.rows, 3)
	assert.Len(t, snap.running.view.unowned, 2)

	inst.selectApp("a/play")
	fx.tables, fx.sqls = nil, nil
	inst.refresh()
	assert.False(t, slices.Contains(fx.tables, tableServices), "an app's page does not read what the running tab lists")
	assert.NotContains(t, fx.sqls, runWindowsSql, "of the windows it asks for the app's own")
	assert.Contains(t, fx.sqls, openSql)
	assert.Len(t, inst.snapshot().running.view.rows, 3, "the last Running read stays until the page reads again")

	inst.setView(viewRunning)
	fx.tables = nil
	inst.refresh()
	assert.True(t, slices.Contains(fx.tables, tableWindows))
	assert.False(t, slices.Contains(fx.tables, tableAppState), "nor does the running tab read the app's page")
	assert.Equal(t, "a/play", inst.selected, "the selection stays for the apps tab")
}

func TestListRunning(t *testing.T) {
	inst := opsFixture(t)
	out, err := query[struct{}, Running](t, inst, opListRunning, struct{}{})
	require.NoError(t, err)
	assert.Empty(t, out.Windows, "the fixture serves no windows")

	w, f, tk := runningFixture()
	inst.mu.Lock()
	inst.snap.running = running{view: assembleRunning(&w, &f, &tk), read: time.Now()}
	inst.mu.Unlock()
	out, err = query[struct{}, Running](t, inst, opListRunning, struct{}{})
	require.NoError(t, err)
	require.Len(t, out.Windows, 3)
	assert.EqualValues(t, 2, out.Windows[0].Key)
	assert.EqualValues(t, 9000, out.Windows[0].P95Us)
	assert.Equal(t, 2, out.Windows[1].Tasks)
	assert.Equal(t, "run the query", out.Windows[1].OldestTask)
	require.Len(t, out.Unowned, 2)
	assert.EqualValues(t, 7, out.Unowned[1].OwnerInstanceKey)
	assert.EqualValues(t, 16000, out.LoopP50Us)
	assert.False(t, out.ReadAt.IsZero())
	assert.False(t, out.Truncated)

	many := runningView{rows: make([]runningRow, runningListed+1)}
	assert.True(t, runningResult(many, time.Now(), nil, bgjob.Snapshot{}).Truncated)
	assert.Len(t, runningResult(many, time.Now(), nil, bgjob.Snapshot{}).Windows, runningListed)
}

func TestRunningFilterMatchesWindowsAndTheirTasks(t *testing.T) {
	w, f, tk := runningFixture()
	v := assembleRunning(&w, &f, &tk)
	keys := func(filter string) (out []uint64) {
		ff := batteryOf(filter)
		for i := range v.rows {
			if windowMatches(&v.rows[i], ff) {
				out = append(out, v.rows[i].key)
			}
		}
		return
	}
	assert.Equal(t, []uint64{2, 1, 3}, keys("  "), "an empty filter keeps every window")
	assert.Equal(t, []uint64{1}, keys("PLAY"), "the app id or name, case ignored")
	assert.Equal(t, []uint64{2}, keys("chat"))
	assert.Equal(t, []uint64{1}, keys("query"), "a task's title finds its window")
	assert.Empty(t, keys("nothing"))
	assert.Equal(t, []uint64{1}, keys("play ^run"), "every pattern is found, each where it matches")
	assert.Empty(t, keys("play idle"))
	assert.Empty(t, keys("(play"), "a pattern that is no expression matches literally")

	assert.True(t, unownedMatches(&v.unowned[1], batteryOf("write")), "a task's title")
	assert.True(t, unownedMatches(&v.unowned[0], batteryOf("svc")), "a task's kind")
	assert.False(t, unownedMatches(&v.unowned[0], batteryOf("play")))
}

// The grid draws the sort's order, filtered; a filter that admits nothing
// draws nothing, not every row.
func TestShownOrderFiltersTheSortOrder(t *testing.T) {
	even := func(i int64) bool { return i%2 == 0 }
	assert.Equal(t, []int64{0, 2}, shownOrder(nil, 4, even, nil), "record order")
	assert.Equal(t, []int64{2, 0}, shownOrder([]int64{3, 2, 1, 0}, 4, even, nil), "the sort's order")
	none := shownOrder(nil, 4, func(int64) bool { return false }, nil)
	assert.NotNil(t, none)
	assert.Empty(t, none)
}

// The record carries each column's sort key, row i being the view's row i,
// and a window with no frames sorts below every sampled one.
func TestRunningRecords(t *testing.T) {
	w, f, tk := runningFixture()
	v := assembleRunning(&w, &f, &tk)
	var g runningGrids
	defer g.release()
	cx := &cellCtx{}
	g.records(&running{view: v, read: time.Unix(1, 0)}, cx)
	require.EqualValues(t, 3, g.windows.NumRows())
	require.EqualValues(t, len(windowColumns), g.windows.NumCols())
	assert.EqualValues(t, 2, g.unowned.NumRows())
	p95 := slices.IndexFunc(windowColumns, func(col gridColumn[runningRow]) bool { return col.header == "slow frame" })
	assert.Equal(t, "[9000 1200 -1]", g.windows.Column(p95).String())

	first := g.windows
	g.records(&running{view: v, read: time.Unix(1, 0)}, cx)
	assert.Same(t, first, g.windows, "the same read keeps its record")
	g.records(&running{view: v, read: time.Unix(2, 0)}, cx)
	assert.NotSame(t, first, g.windows, "a new read rebuilds it")

	second := g.windows
	cx.cpu = &cpuMeasurement{at: time.Unix(3, 0), length: time.Second, open: map[uint64]bool{1: true, 2: true},
		byWindow: map[uint64]time.Duration{2: 300 * time.Millisecond}}
	g.records(&running{view: v, read: time.Unix(2, 0)}, cx)
	assert.NotSame(t, second, g.windows, "a new measurement rebuilds it")
	cpu := slices.IndexFunc(windowColumns, func(col gridColumn[runningRow]) bool { return col.header == "CPU" })
	assert.Equal(t, "[300 0 -1]", g.windows.Column(cpu).String(), "per mille of one core; window 3 was not measured")

	var sort recordtable.SortState
	sort.ClickedFrom(p95, true)
	order := sort.OrderFor(g.windows, g.windows.NumRows())
	assert.Equal(t, []int64{0, 1, 2}, order, "descending: chat, play, then the window with no frames")
}
