package jackstay

import (
	"errors"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
)

// A stale result puts one error on the board naming the tables; the next
// result that is not stale clears it.
func TestAStaleResultIsAConditionOnTheBoard(t *testing.T) {
	inst := phaseApp()
	p := testPlan(table("a", "t"))
	inst.adoptPlan(&p, planSaved{name: "p.json"})
	inst.takeStepResult(&stepResult{stale: []string{"a.t: the sorting key changed"}, epoch: inst.planEpoch})
	e, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "plan_stale", e.Code)
	assert.Equal(t, problems.SeverityError, e.Severity)
	assert.Equal(t, []problems.Value{{Key: "moved", Value: "1"}}, e.Values)
	assert.Equal(t, []string{"a.t: the sorting key changed"}, e.Items, "one item per table, with its reason")
	assert.Equal(t, e.Message, inst.statusError(), "get_plan's Error reads the board")

	inst.takeStepResult(&stepResult{plan: p, skipped: []string{"a.u: verdict create (apply the DDL first)"}, note: "content compared", epoch: inst.planEpoch})
	s := inst.problems.Snapshot()
	require.Len(t, s.Entries, 1)
	assert.Equal(t, "tables_skipped", s.Entries[0].Code)
	assert.Equal(t, problems.SeverityWarning, s.Entries[0].Severity)
	assert.Empty(t, inst.statusError(), "a warning is not the status line's error")
	assert.Equal(t, "content compared", inst.note)
}

// A long list is carried whole, one item per table, with its count in the
// values.
func TestALongSkippedListIsCarriedWhole(t *testing.T) {
	inst := phaseApp()
	items := make([]string, 40)
	for i := range items {
		items[i] = "a.t" + strconv.Itoa(i) + ": skipped"
	}
	inst.setSkipped(items)
	e, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, items, e.Items)
	assert.Equal(t, []problems.Value{{Key: "skipped", Value: "40"}}, e.Values)
	inst.setSkipped(nil)
	assert.True(t, inst.problems.Snapshot().Empty())
}

// A failed save stays until a save succeeds; planning with no database
// ticked is a condition the next plan clears, not one the person dismisses.
func TestSaveFailureClearsOnTheNextSave(t *testing.T) {
	inst := phaseApp()
	inst.noteSaved(planSaved{err: errors.New("disk full")})
	e, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "save_failed", e.Code)
	assert.Equal(t, "disk full", e.CauseText)
	inst.noteSaved(planSaved{name: "p.json"})
	assert.True(t, inst.problems.Snapshot().Empty())

	inst.disc = &discovered{}
	inst.startStructure()
	e, ok = inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "no_database", e.Code)
	assert.Equal(t, problems.LifeCondition, e.Life)
	assert.False(t, inst.problems.Dismiss(e.Id), "a condition is not dismissed")
}
