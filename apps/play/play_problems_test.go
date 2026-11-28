package play

import (
	"context"
	"errors"
	"testing"

	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

func newProblemsTestApp(t *testing.T) (inst *PlayApp) {
	t.Helper()
	inst = NewPlayApp(nil, newLiveQueryGraph(nil, memory.NewGoAllocator(), 4), "SELECT 1", nil)
	require.NotNil(t, inst.Problems(), "a PlayApp built without a host keeps a board of its own")
	return
}

// A failed run is a condition of the run: its advice is the sentence, the
// server's text the cause, and the next run that lands clears it.
func TestRunFailureIsAConditionWithItsAdvice(t *testing.T) {
	inst := newProblemsTestApp(t)
	serverErr := eh.Errorf("clickhouse http 500: %w", errors.New("Code: 184. DB::Exception: Aggregate function any(tot) AS tot is found inside another aggregate function in query. (ILLEGAL_AGGREGATION)"))
	inst.checkRunProblem(serverErr)
	e, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, problemSourceRun, e.Source)
	assert.Equal(t, "query_failed", e.Code)
	assert.Equal(t, problems.SeverityError, e.Severity)
	assert.Equal(t, problems.LifeCondition, e.Life)
	assert.Contains(t, e.Message, "The alias tot has the name of a column it aggregates")
	assert.Equal(t, serverErr.Error(), e.CauseText, "the server's text is the cause, verbatim")

	// The same failure stated again, frame after frame, changes nothing.
	v := inst.problems.Snapshot().Version
	inst.checkRunProblem(serverErr)
	assert.Equal(t, v, inst.problems.Snapshot().Version)

	inst.checkRunProblem(nil)
	assert.True(t, inst.problems.Snapshot().Empty(), "a run that lands clears the failure")
}

// Without advice the server's text is the message; a cancel is a warning.
func TestRunFailureWithoutAdviceAndCancel(t *testing.T) {
	inst := newProblemsTestApp(t)
	inst.checkRunProblem(errors.New("Code: 47. DB::Exception: Unknown expression identifier `w`. (UNKNOWN_IDENTIFIER)"))
	e, _ := inst.problems.Snapshot().Worst()
	assert.Equal(t, "Code: 47. DB::Exception: Unknown expression identifier `w`. (UNKNOWN_IDENTIFIER)", e.Message)

	inst.checkRunProblem(eh.Errorf("fetch: %w", context.Canceled))
	e, _ = inst.problems.Snapshot().Worst()
	assert.Equal(t, "run_cancelled", e.Code)
	assert.Equal(t, problems.SeverityWarning, e.Severity)
	assert.Len(t, inst.problems.Snapshot().Entries, 1, "the run's source holds its one current view")
}

// A failed load is a condition the next load that ends replaces; a dialog
// the person closed is no failure.
func TestLoadFailureClearsOnTheNextLoad(t *testing.T) {
	inst := newProblemsTestApp(t)
	inst.setLoadErr("The chosen file could not be read, so nothing was loaded.", errors.New("handle read: permission denied"))
	s := inst.problems.Snapshot().Source(problemSourceLoad)
	require.Len(t, s.Entries, 1)
	assert.Equal(t, "load_failed", s.Entries[0].Code)
	assert.Equal(t, "handle read: permission denied", s.Entries[0].CauseText)
	inst.setLoadErr("", nil)
	assert.True(t, inst.problems.Snapshot().Empty())
}

// A failed act is an event: it clears the outcome note it would contradict,
// repeats count, and the reader's dismiss removes it.
func TestFailedActIsADismissibleEvent(t *testing.T) {
	inst := newProblemsTestApp(t)
	inst.setActionNote("copied the buffer")
	for range 2 {
		inst.reportProblem(problemSourceCopy, problems.Problem{Code: "copy_failed", Cause: errors.New("broker: no clipboard"),
			Message: "Nothing was copied: the clipboard did not take the buffer."})
	}
	assert.Empty(t, inst.actionNoteNow(), "the success the failure replaced does not come back after a dismiss")
	e, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, problems.LifeEvent, e.Life)
	assert.Equal(t, uint32(2), e.Count)

	inst.applyProblemResult(problemview.Result{Dismiss: e.Id})
	assert.True(t, inst.problems.Snapshot().Empty())
}

// get_state's notice keeps its words for a failed write, now the board's.
func TestFailedWriteKeepsItsNotice(t *testing.T) {
	inst := newProblemsTestApp(t)
	inst.problems.Check(problemSourceWrite, errors.New("Code: 60. DB::Exception: Table t does not exist\nmore"), problems.Problem{Code: "write_failed"})
	st := snapshotState(inst)
	assert.Equal(t, "write failed: Code: 60. DB::Exception: Table t does not exist", st.Result.Notice)
}
