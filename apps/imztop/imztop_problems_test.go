package imztop

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

// Failed collectors are one warning naming the domains, and it goes when a
// sample arrives without them.
func TestProblemsCollectorErrorsLandAndClear(t *testing.T) {
	inst := newApp()
	snap := &PublishedSnapshot{Errors: map[sysmsnap.Domain]error{
		"disk": errors.New("permission denied"),
		"cpu":  errors.New("no such file"),
		"gpu":  nil,
	}}
	inst.publishProblems(snap)
	got, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "collector_errors", got.Code)
	assert.Equal(t, problems.SeverityWarning, got.Severity)
	assert.Equal(t, problems.LifeCondition, got.Life)
	assert.Equal(t, []problems.Value{{Key: "cpu", Value: "no such file"}, {Key: "disk", Value: "permission denied"}}, got.Values)
	assert.Contains(t, got.Message, "2 collector(s)")

	v := inst.problems.Snapshot().Version
	inst.publishProblems(snap)
	assert.Equal(t, v, inst.problems.Snapshot().Version, "the same sample re-states nothing")

	inst.publishProblems(&PublishedSnapshot{})
	assert.True(t, inst.problems.Snapshot().Empty())
}

// A replay that could not open is a condition anchored to the replay bar,
// offering the way back to live; it goes with the failed state.
func TestProblemsReplayFailure(t *testing.T) {
	inst := newApp()
	inst.frameReplay = ReplayStatus{State: ReplayFailed, Err: errors.New("dial tcp: refused"), Host: "h1"}
	inst.publishProblems(nil)
	got, ok := inst.problems.Snapshot().Anchored(anchorReplay).Worst()
	require.True(t, ok)
	assert.Equal(t, "replay_failed", got.Code)
	assert.Equal(t, opLeaveReplay, got.Action.Op)
	assert.Equal(t, "dial tcp: refused", got.CauseText)

	inst.frameReplay = ReplayStatus{State: ReplayOff}
	inst.publishProblems(nil)
	assert.True(t, inst.problems.Snapshot().Empty())
}

// The sampler's start is a window-wide condition.
func TestProblemsSamplerFailure(t *testing.T) {
	inst := newApp()
	inst.checkSampler(errors.New("no bus"))
	got, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "sampler_failed", got.Code)
	assert.Empty(t, got.Anchor)
	inst.checkSampler(nil)
	assert.True(t, inst.problems.Snapshot().Empty())
}
