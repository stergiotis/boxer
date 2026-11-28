package imzrt

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
)

// A failed capture is a condition of the kind's source on the window's
// board, anchored to the Profiles tab; the kind's next successful run
// clears it, and list_profiles reads the same message.
func TestProblemsCaptureFailureLandsAndClears(t *testing.T) {
	inst := newApp()
	spec, err := profileKindOf("goroutine")
	require.NoError(t, err)
	e := profiles.entry(spec.key)

	require.True(t, e.job.Start(nil, bgjob.Spec{Kind: "test"}, func(ctx context.Context) (*profileCapture, error) {
		return nil, errors.New("boom")
	}))
	require.Eventually(t, func() bool { return !e.job.Running() }, 5*time.Second, 5*time.Millisecond)
	inst.publishProblems(nil)
	// Other tests leave other kinds failed; the hub is process-wide.
	got, ok := inst.problems.Snapshot().Source(profileSource(spec)).Worst()
	require.True(t, ok)
	assert.Equal(t, "capture_failed", got.Code)
	assert.Equal(t, problems.LifeCondition, got.Life)
	assert.Equal(t, anchorProfiles, got.Anchor)
	assert.Equal(t, "boom", got.CauseText)
	assert.Equal(t, got.Message, profileRowOf(spec).LastError)

	require.True(t, e.job.Start(nil, bgjob.Spec{Kind: "test"}, func(ctx context.Context) (*profileCapture, error) {
		return &profileCapture{revision: 1, rows: 1}, nil
	}))
	require.Eventually(t, func() bool { return !e.job.Running() }, 5*time.Second, 5*time.Millisecond)
	inst.publishProblems(nil)
	assert.True(t, inst.problems.Snapshot().Source(profileSource(spec)).Empty())
	assert.Empty(t, profileRowOf(spec).LastError)
	_, _, _ = e.job.TakeResult()
}

// The sampler's start is a window-wide condition.
func TestProblemsSamplerFailure(t *testing.T) {
	inst := newApp()
	inst.publishProblems(errors.New("no metrics"))
	got, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "sampler_failed", got.Code)
	assert.Empty(t, got.Anchor)
	inst.publishProblems(nil)
	assert.Empty(t, inst.problems.Snapshot().Source("sampler").Entries)
}
