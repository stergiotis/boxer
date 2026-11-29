package trailviewer

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/trailviewer/verdict"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence"
)

// slowTrail verifies every run at once but one, which it holds until its
// context ends, and counts the runs it was asked for.
type slowTrail struct {
	fakeTrail
	slow  string
	asked []string
}

func (inst *slowTrail) VerifySeals(ctx context.Context, run string) (evidence.SealBreak, []uint64, []uint64, error) {
	inst.asked = append(inst.asked, run)
	if run == inst.slow {
		<-ctx.Done()
		return evidence.SealBreak{}, nil, nil, ctx.Err()
	}
	return evidence.SealBreak{}, nil, nil, nil
}

// Each run's read has a deadline of its own: a run that takes too long is
// unverified, and the runs after it are still read.
func TestVerdictsHaveADeadlineEach(t *testing.T) {
	old := verdictTimeout
	verdictTimeout = 50 * time.Millisecond
	t.Cleanup(func() { verdictTimeout = old })
	tr := &slowTrail{slow: "big"}
	src := &Source{Trail: tr}
	lines, read := readVerdicts(context.Background(), src, []string{"big", "a", "b"}, nil)
	require.Len(t, lines, 3)
	assert.Equal(t, verdict.StateUnverified, lines[0].State)
	assert.Equal(t, verdict.StateHolds, lines[1].State)
	assert.Equal(t, verdict.StateHolds, lines[2].State)
	assert.Equal(t, []string{"big", "a", "b"}, read)
}

// A settled verdict of another run is reused for otherRunEvery; the
// current run, and an unverified line, are read every time.
func TestVerdictReuse(t *testing.T) {
	now := time.Now()
	vc := &verdictCache{
		lines: []verdict.Line{
			{Run: "cur", State: verdict.StateHolds},
			{Run: "old", State: verdict.StateHolds},
			{Run: "failed", State: verdict.StateUnverified},
			{Run: "stale", State: verdict.StateBroken},
		},
		readAt: map[string]time.Time{"cur": now, "old": now.Add(-time.Minute), "failed": now, "stale": now.Add(-otherRunEvery)},
	}
	reuse := vc.reusable(now, "cur", []string{"cur", "old", "failed", "stale"})
	assert.Equal(t, map[string]verdict.Line{"old": {Run: "old", State: verdict.StateHolds}}, reuse)

	tr := &slowTrail{}
	lines, read := readVerdicts(context.Background(), &Source{Trail: tr}, []string{"old", "failed"}, reuse)
	assert.Equal(t, []string{"failed"}, read)
	assert.Equal(t, []string{"failed"}, tr.asked, "the reused run is not verified again")
	assert.Equal(t, verdict.StateHolds, lines[0].State)
}
