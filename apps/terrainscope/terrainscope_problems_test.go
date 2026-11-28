package terrainscope

import (
	"errors"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/terrainscope/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// A failed sweep is a condition offering Retry; the remedy relaunches, and
// the condition goes with the error. The tiles that did not open are a
// process-wide record, so the test needs them open (the zero state).
func TestProblemsSweepFailureLandsAndClears(t *testing.T) {
	if samplerErr != nil {
		t.Skip("the tiles record stands in for the sweep's when the sampler failed")
	}
	inst := phaseApp()
	inst.stage = selectionStagePt2
	inst.sweepErr = errors.New("elevation tiles not available under the points")
	inst.haveLaunched = true
	inst.publishProblems()
	got, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "sweep_failed", got.Code)
	assert.Equal(t, problems.LifeCondition, got.Life)
	assert.Equal(t, opRetry, got.Action.Op)
	assert.Equal(t, "elevation tiles not available under the points", got.CauseText)

	inst.applyProblemResult(problemview.Result{Invoked: true, Action: got.Action, ActionId: got.Id})
	assert.False(t, inst.haveLaunched, "the remedy is Retry")
	inst.sweepErr = nil
	inst.publishProblems()
	assert.True(t, inst.problems.Snapshot().Empty())
}

// A seed that is not four numbers is a warning event of Mount, read back
// as seed_problem, and the person dismisses it.
func TestProblemsBadSeedIsAnEvent(t *testing.T) {
	inst := phaseApp()
	mc := app.NewStaticMountContext(launchcfg.AppId, zerolog.Nop(), nil, nil, nil)
	require.NoError(t, inst.Mount(mc))
	inst.applySeed("46.9,8.2,east")
	assert.Equal(t, selectionStageNone, inst.stage)
	got, ok := inst.problems.Snapshot().Source("seed").Worst()
	require.True(t, ok)
	assert.Equal(t, "seed_invalid", got.Code)
	assert.Equal(t, problems.SeverityWarning, got.Severity)
	assert.Equal(t, problems.LifeEvent, got.Life)
	assert.Equal(t, got.Message, inst.opsSnapshot().seedErr)
	inst.applyProblemResult(problemview.Result{Dismiss: got.Id})
	assert.True(t, inst.problems.Snapshot().Source("seed").Empty())
}
