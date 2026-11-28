package tally

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
)

// A connection that failed is a condition on the board, not the status
// note; the catalog's Status reads it from the board.
func TestNotConnectedIsAConditionOnTheBoard(t *testing.T) {
	inst := newApp()
	inst.status = "connecting…"
	_, _, _, _ = inst.conn.Demand("connect", func(context.Context) (*storeConn, error) {
		return nil, errors.New("dial tcp 127.0.0.1:9000: connect: connection refused")
	})
	require.Eventually(t, func() bool {
		_, done, _, _ := inst.conn.Demand("connect", nil)
		return done
	}, 2*time.Second, 5*time.Millisecond)
	assert.Nil(t, inst.store())
	e, ok := inst.problems.Snapshot().Worst()
	require.True(t, ok)
	assert.Equal(t, "not_connected", e.Code)
	assert.Equal(t, problems.LifeCondition, e.Life)
	assert.Contains(t, e.CauseText, "connection refused")
	assert.Empty(t, inst.status, "the note no longer carries the failure")
	assert.Equal(t, "Error: "+e.Message, inst.statusLine())
}

// A refused or failed copy is an event with no note; a copy that left is a
// note and no problem.
func TestCopyOutcomeSplitsNotesFromProblems(t *testing.T) {
	note, p, failed := copyOutcome("the SFTP path", clipboardbroker.CopyRecord{}, errors.New("broker gone"))
	assert.True(t, failed)
	assert.Empty(t, note)
	assert.Equal(t, "copy_failed", p.Code)

	note, _, failed = copyOutcome("the SFTP path", clipboardbroker.CopyRecord{Handle: "h1"}, nil)
	assert.False(t, failed)
	assert.Contains(t, note, "by reference (h1)")

	inst := newApp()
	_, p, _ = copyOutcome("x", clipboardbroker.CopyRecord{}, errors.New("broker gone"))
	inst.problems.Report(srcCopy, p)
	inst.problems.Report(srcCopy, p)
	e, _ := inst.problems.Snapshot().Worst()
	assert.Equal(t, uint32(2), e.Count, "a repeat is counted, not added")
	assert.True(t, inst.problems.Dismiss(e.Id))
	assert.Equal(t, "", inst.statusLine())
}
