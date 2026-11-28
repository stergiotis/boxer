package agentconsole

import (
	"testing"

	"github.com/rs/zerolog"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
)

func TestTheConsoleRegisters(t *testing.T) {
	m, ok := app.LookupManifest(AppId)
	require.True(t, ok)
	assert.Nil(t, m.Operations, "a coordinator offers no operations of its own")
}

// A gesture that lacks what it needs is an event on the board, and a
// dismiss takes it off; nothing is asked of the host.
func TestAGestureWithoutAGrantLandsOnTheBoard(t *testing.T) {
	inst := newApp()
	// Mount attaches the board; this test does not mount.
	inst.problems = problems.NewBoard(AppId, 0, zerolog.Nop())
	inst.call()
	snap := inst.problems.Snapshot()
	require.Len(t, snap.Entries, 1)
	e := snap.Entries[0]
	assert.Equal(t, "needs_grant_and_key", e.Code)
	assert.Equal(t, problems.LifeEvent, e.Life)
	assert.Equal(t, problems.SeverityError, e.Severity)
	assert.Empty(t, inst.note, "the failure is not also the outcome note")
	assert.Empty(t, inst.rows, "no call was sent")

	inst.call()
	snap = inst.problems.Snapshot()
	require.Len(t, snap.Entries, 1, "a repeat counts on the same record")
	assert.Equal(t, uint32(2), snap.Entries[0].Count)

	assert.True(t, inst.problems.Dismiss(e.Id))
	assert.True(t, inst.problems.Snapshot().Empty())
}
