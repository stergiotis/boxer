package watchbill

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

// The sentence says where a job stands and what comes next, and names the
// one cause a queued job's own row cannot show: no live worker takes it.
func TestStanding(t *testing.T) {
	now := time.Date(2026, 9, 15, 10, 0, 0, 0, time.UTC)
	mail := &workerCols{RunId: []string{"r1"}, Host: []string{"cell-a"}, Kinds: [][]string{{"mail.send"}}, Queues: [][]string{{"default"}},
		MaxWorkers: []int64{1}, StartedAt: []string{""}, Alive: []bool{true}, Local: []bool{false}, Running: [][]string{nil}, LastTick: []string{""},
		PollMs: []int64{0}, Serving: []bool{false}, Sweeping: []bool{false}}
	job := func(state string) watchbillstore.Job {
		return watchbillstore.Job{Kind: "mail.send", Queue: "default", State: state, Attempt: 2, MaxAttempts: 3, WorkerRun: "r1",
			RunAfter: now.Add(-5 * time.Minute), FinishedAt: now.Add(-90 * time.Minute)}
	}
	say := func(j watchbillstore.Job) string { return standing(j, mail, true, now) }

	assert.Equal(t, "Waiting for a worker, due 5 min ago.", say(job(watchbillstore.StateQueued)))
	assert.Equal(t, "Attempt 2 of 3 is running on cell-a.", say(job(watchbillstore.StateRunning)))
	assert.Equal(t, "Attempt 2 of 3 failed; the next is due 5 min ago.", say(job(watchbillstore.StateFailed)))
	assert.Equal(t, "Finished 1 h 30 min ago, on attempt 2 of 3.", say(job(watchbillstore.StateSucceeded)))
	assert.Equal(t, "The worker that ran attempt 2 of 3 went silent.", say(job(watchbillstore.StateAbandoned)))

	later := job(watchbillstore.StateQueued)
	later.RunAfter = now.Add(3 * time.Hour)
	assert.Equal(t, "Due in 3 h.", say(later))

	other := job(watchbillstore.StateQueued)
	other.Queue = "bulk"
	assert.Contains(t, say(other), "No live worker takes this kind on this queue")
	assert.NotContains(t, standing(other, mail, false, now), "No live worker", "unread workers are not said to be absent")
	other.State = watchbillstore.StateSucceeded
	assert.NotContains(t, say(other), "No live worker", "a finished job waits for none")
	mail.Queues[0] = nil
	assert.True(t, served(watchbillstore.Job{Kind: "mail.send", Queue: "bulk"}, mail), "a worker that names no queue takes every one")

	for _, s := range watchbillstore.AllStates {
		assert.NotEmpty(t, say(job(s)), s)
		assert.NotEmpty(t, meaningOf(s), s)
	}
}

// In each state what is greyed agrees with what the catalog would refuse,
// and a greyed verb has a reason in words.
func TestVerbsAgreeWithTheCatalog(t *testing.T) {
	for _, s := range watchbillstore.AllStates {
		retry, cancel, line := verbsFor(s, true, 0)
		assert.Equal(t, watchbillstore.IsFinal(s), retry == "", s)
		assert.Equal(t, cancellable(s), cancel == "", s)
		assert.NotEmpty(t, line, s)
		retry, cancel, _ = verbsFor(s, true, 1)
		assert.NotEmpty(t, retry, "one request at a time")
		assert.NotEmpty(t, cancel, "one request at a time")
	}
	retry, cancel, _ := verbsFor("", false, 0)
	assert.Equal(t, whyNoJob, retry)
	assert.Equal(t, whyNoJob, cancel)
}

func TestTimesReadAsWords(t *testing.T) {
	now := time.Date(2026, 9, 15, 10, 0, 0, 0, time.UTC)
	for want, d := range map[string]time.Duration{
		"now": 0, "in 12 s": 12 * time.Second, "in 2 h 59 min": 3*time.Hour - time.Second, "in 2 d": 48 * time.Hour,
		"59 min ago": -time.Hour + time.Second, "1 d 2 h ago": -26 * time.Hour,
	} {
		assert.Equal(t, want, humanfmt.Away(now.Add(d), now))
	}
	assert.Equal(t, "10 min", durationOf(600_000))
	assert.Equal(t, "250 ms", durationOf(250))
	assert.Equal(t, "none", durationOf(0))
	assert.Equal(t, "Dec 23 20:31:40.773", trailTime("2026-12-23T20:31:40.773306975Z"))
	assert.Equal(t, "soon", trailTime("soon"), "text that is no time is shown as it came")

	due := watchbillstore.Job{State: watchbillstore.StateQueued, RunAfter: now.Add(5 * time.Minute)}
	assert.Equal(t, "in 5 min", momentText(due, now, false))
	done := watchbillstore.Job{State: watchbillstore.StateSucceeded, RunAfter: now.Add(-time.Hour), FinishedAt: now.Add(-time.Minute)}
	assert.Equal(t, "1 min ago", momentText(done, now, false))
	done.FinishedAt = now.Add(-22*time.Hour - 32*time.Minute)
	assert.Equal(t, "22 h ago", momentText(done, now, true))
	done.FinishedAt = now.Add(-49 * time.Hour)
	assert.Equal(t, "2 d ago", momentText(done, now, true))
}

// The count says when the read stopped at its bound (W9).
func TestListedText(t *testing.T) {
	now := time.Now()
	assert.Equal(t, "No list read so far", listedText(0, 0, time.Time{}, now))
	assert.Equal(t, "1 of 1 job shown, read 2 s ago", listedText(1, 1, now.Add(-2*time.Second), now))
	assert.Contains(t, listedText(3, listLimit, now, now), "only the newest 500 are read")
}

// Every state of the window draws, its menus included: nothing read, a
// failed read, no jobs, no match, a job that is not listed, and the seeded
// window with each job selected and a trail row unfolded.
func TestTheWindowDrawsInEveryState(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	inst := tourInit(ids).(*App)
	draw := func(name string) {
		t.Helper()
		require.NotPanics(t, func() {
			inst.render()
			inst.RenderMenus(nil)
		}, name)
	}
	draw("seeded")
	inst.shownEvent = 1
	draw("a trail row unfolded")
	inst.shownWorker = tourWorkers.RunId[0]
	draw("a worker unfolded")
	for _, j := range slices.Clone(tourJobs) {
		inst.selectedID = j.ID
		draw(j.State)
	}
	inst.selectedID = "elsewhere"
	draw("not listed")
	inst.setFilters([]string{watchbillstore.StateQueued}, "nothing-matches")
	draw("no match")
	inst.setFilters(nil, "")
	inst.selectedID = ""
	inst.snap = snapshot{reads: true, refreshed: time.Now()}
	draw("no jobs, no workers")
	inst.snap = snapshot{}
	draw("nothing read")
	inst.problems.Report(srcList, problems.Problem{Code: "list_failed", Message: "no"})
	draw("a failed read")
}

// Asking for what went wrong is one gesture over three states.
func TestTroubleStatesAreStates(t *testing.T) {
	for _, s := range troubleStates {
		assert.Contains(t, watchbillstore.AllStates, s)
	}
}

// The menu's item for what went wrong is a checked item: a click sets the
// filter, and a second one takes it off.
func TestTheTroubleItemTicksAndUnticks(t *testing.T) {
	t.Cleanup(egui2test.Install())
	ids := c.NewWidgetIdStack()
	inst := tourInit(ids).(*App)
	inst.setFilters(nil, "")
	sm := c.CurrentApplicationState.StateManager
	click := func() {
		sm.ScriptReset()
		for range c.IdScope(ids.PrepareStr("menu-list")) {
			sm.ScriptResponse(widgethandle.Make(ids.PrepareStr("trouble").Derive()), c.PrimaryClickedResponseFlags)
		}
		inst.RenderMenus(nil)
	}
	click()
	assert.ElementsMatch(t, troubleStates, inst.filters.stateList())
	click()
	assert.Empty(t, inst.filters.stateList())
}
