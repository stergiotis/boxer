package trailviewer

import (
	"context"
	"fmt"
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
	// breaks is the run whose stream reads broken.
	breaks string
}

func (inst *slowTrail) VerifySeals(ctx context.Context, run string) (evidence.SealBreak, []uint64, []uint64, error) {
	inst.asked = append(inst.asked, run)
	if run == inst.slow {
		<-ctx.Done()
		return evidence.SealBreak{}, nil, nil, ctx.Err()
	}
	if run == inst.breaks && run != "" {
		return evidence.SealBreak{Why: evidence.SealBreakPrev, Seal: 3}, nil, nil, nil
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
	lines := readVerdicts(context.Background(), src, []string{"big", "a", "b"})
	require.Len(t, lines, 3)
	assert.Equal(t, verdict.StateUnverified, lines[0].State)
	assert.Equal(t, verdict.StateHolds, lines[1].State)
	assert.Equal(t, verdict.StateHolds, lines[2].State)
	assert.Equal(t, []string{"big", "a", "b"}, tr.asked)
}

// The current run is read again every verdictEvery, another run's settled
// line after otherRunEvery and an unverified one sooner; a run never read
// comes before one read before, and the current run before both.
func TestWhichVerdictsAreDue(t *testing.T) {
	now := time.Now()
	held := func(st verdict.StateE, ago time.Duration) heldVerdict {
		return heldVerdict{line: verdict.Line{State: st}, at: now.Add(-ago)}
	}
	vc := &verdictCache{
		runs: []string{"old", "stale", "failed", "new", "cur"},
		held: map[string]heldVerdict{
			"cur":    held(verdict.StateHolds, verdictEvery),
			"old":    held(verdict.StateHolds, time.Minute),
			"failed": held(verdict.StateUnverified, time.Minute),
			"stale":  held(verdict.StateBroken, otherRunEvery),
		},
	}
	assert.Equal(t, []string{"cur", "new", "stale", "failed"}, vc.due(now, "cur"))
	vc.held["cur"] = held(verdict.StateHolds, verdictEvery-time.Second)
	vc.held["failed"] = held(verdict.StateUnverified, verdictEvery-time.Second)
	assert.Equal(t, []string{"new", "stale"}, vc.due(now, "cur"))
}

// Every run among the rows gets a line, however many there are: a batch of
// verdictRuns at a time, with no wait between batches, and a broken chain in
// the last one read raises its rows.
func TestEveryRunIsReadInBatches(t *testing.T) {
	const n = 2*verdictRuns + 3
	tr := &slowTrail{breaks: "run-18"}
	src := &Source{Exec: &fakeExec{}, Trail: tr}
	runs := make([]string, 0, n)
	rows := make([]Row, 0, n)
	for i := range n {
		runs = append(runs, fmt.Sprintf("run-%02d", i))
		rows = append(rows, Row{Id: uint64(i + 1), Run: runs[i]})
	}
	assert.Equal(t, runs, runsOf(append(rows, rows...)), "each run once, none dropped")

	vc := &verdictCache{}
	now := time.Now()
	vc.tick(now, src, runs)
	_, unread := everyVerdict(runs, vc.lines)
	assert.Equal(t, n, unread, "nothing is read before the first batch lands")
	assert.Equal(t, reasonNotRead, vc.line("run-18").Reason)
	require.Eventually(t, func() bool {
		vc.tick(now, src, runs)
		return len(vc.lines) == n
	}, 5*time.Second, time.Millisecond)
	assert.Equal(t, runs, tr.asked, "each run is read once")
	_, unread = everyVerdict(runs, vc.lines)
	assert.Zero(t, unread)
	assert.Equal(t, verdict.StateBroken, vc.line("run-18").State)
	exc := evaluateExceptions(rows, nil, nil, vc.lines, nil)
	require.Len(t, exc.open, 1)
	assert.Equal(t, uint64(n), exc.open[0].Id)

	// Nothing is due until an interval ends, which three batches stretch.
	assert.Empty(t, vc.due(vc.at.Add(otherRunEvery), ""))
	assert.Len(t, vc.due(vc.at.Add(3*otherRunEvery), ""), verdictRuns)

	// A narrower question keeps the lines it has, and drops the others from
	// what it lists without forgetting them.
	vc.tick(now, src, runs[:2])
	assert.Len(t, vc.lines, 2)
	vc.tick(now, src, runs)
	assert.Len(t, vc.lines, n)
	assert.Len(t, tr.asked, n)
}

// Past verdictBadges runs the evidence line puts the defects first and
// counts the others, so a break in the last run is on screen.
func TestTheEvidenceLineNamesDefectsFirst(t *testing.T) {
	runs := make([]string, 0, 12)
	var lines []verdict.Line
	for i := range 12 {
		r := fmt.Sprintf("run-%02d", i)
		runs = append(runs, r)
		switch i {
		case 9:
		case 10:
			lines = append(lines, verdict.Line{Run: r, State: verdict.StateGap, Count: 1})
		case 11:
			lines = append(lines, verdict.Line{Run: r, State: verdict.StateBroken, Ordinal: 3})
		default:
			lines = append(lines, verdict.Line{Run: r, State: verdict.StateHolds})
		}
	}
	shown, rest := evidenceLine(runs, lines)
	require.Len(t, shown, verdictBadges)
	assert.Equal(t, "run-11", shown[0].Run)
	assert.Equal(t, "run-10", shown[1].Run)
	assert.Equal(t, "run-00", shown[2].Run)
	assert.Equal(t, "and 9 more: 8 hold, 1 not read yet", rest)

	shown, rest = evidenceLine(runs[9:], lines)
	require.Len(t, shown, verdictBadges)
	assert.Equal(t, "run-09", shown[0].Run, "runs that all have a badge keep the table's order")
	assert.Empty(t, rest)
}
