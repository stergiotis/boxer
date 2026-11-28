package imagescope

import (
	"context"
	"errors"
	"image"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/bgjob"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/science/imaging/samples"
	"github.com/stergiotis/boxer/public/science/imaging/tiles"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

// A failed open is the open source's condition, with the reader's error as
// its cause; the next open clears it.
func TestProblemsOpenFailureLandsAndClears(t *testing.T) {
	inst := testApp(t)
	open := func(pic *tiles.Store, err error) {
		require.True(t, inst.startOpen(image.Rectangle{}, func(context.Context, bgjob.Reporter, func(*tiles.Store)) (*tiles.Store, error) {
			return pic, err
		}))
		settle(t, inst, func() bool { return !inst.open.Running() && inst.landedGen == inst.openGen })
	}
	open(nil, errors.New("not an image"))
	got, ok := inst.problems.Snapshot().Source(sourceOpen).Worst()
	require.True(t, ok)
	assert.Equal(t, "open_failed", got.Code)
	assert.Equal(t, problems.SeverityError, got.Severity)
	assert.Equal(t, problems.LifeCondition, got.Life)
	assert.Equal(t, "not an image", got.CauseText)
	assert.Equal(t, "not an image", getView(t, inst).Error, "get_view carries the verbatim cause")

	open(sampleStore(t, samples.NameSmall), nil)
	assert.True(t, inst.problems.Snapshot().Source(sourceOpen).Empty())
	assert.Empty(t, getView(t, inst).Error)
}

// A seed that names no sample is a warning event: get_view's seed_problem
// reads it, and the person dismisses it.
func TestProblemsBadSeedIsAnEvent(t *testing.T) {
	inst := testApp(t)
	inst.applySeeds("no-such-sample", "")
	got, ok := inst.problems.Snapshot().Source(sourceSeed).Worst()
	require.True(t, ok)
	assert.Equal(t, "sample_seed_invalid", got.Code)
	assert.Equal(t, problems.SeverityWarning, got.Severity)
	assert.Equal(t, problems.LifeEvent, got.Life)
	assert.Equal(t, got.Message, getView(t, inst).SeedProblem)

	inst.applyProblemResult(problemview.Result{Dismiss: got.Id})
	assert.True(t, inst.problems.Snapshot().Empty())
	assert.Empty(t, getView(t, inst).SeedProblem)
}

// A refused change to the view is a warning the next change clears; a
// failed request is an event that counts its repeats.
func TestProblemsRefusalAndRequests(t *testing.T) {
	inst := testApp(t)
	inst.setViewRefusal("the zoom is between 1/64 and 64")
	got, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "change_refused", got.Code)
	assert.Equal(t, "The zoom is between 1/64 and 64.", inst.viewRefusal())
	inst.setViewRefusal("")
	assert.True(t, inst.problems.Snapshot().Empty())

	for range 2 {
		inst.reportRequest(sourceRequest, anchorRegions, documentTitle, errors.New("write the file: denied"))
	}
	reqs := inst.problems.Snapshot().Anchored(anchorRegions)
	require.Len(t, reqs.Entries, 1)
	assert.Equal(t, uint32(2), reqs.Entries[0].Count)
	assert.Equal(t, problems.LifeEvent, reqs.Entries[0].Life)
}
