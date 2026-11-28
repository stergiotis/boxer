package mdedit

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
)

// worstOf is the worst record source has on inst's board; it fails the
// test when there is none.
func worstOf(t *testing.T, inst *App, source string) (e problems.Entry) {
	t.Helper()
	e, ok := inst.board().Snapshot().Source(source).Worst()
	require.True(t, ok, "no problem of %s on the board", source)
	return
}

// A failed autosave is a condition: the persist that lands next clears it,
// and the outcome note is not touched.
func TestAutosaveFailureIsAConditionTheNextPersistClears(t *testing.T) {
	inst := &App{src: "hello", status: "earlier"}
	inst.persistDone, inst.persistErr, inst.persistedText = true, errors.New("store gone"), "hello"
	inst.drainAsync()
	e := worstOf(t, inst, sourceAutosave)
	assert.Equal(t, codeAutosaveFailed, e.Code)
	assert.Equal(t, problems.LifeCondition, e.Life)
	assert.Equal(t, problems.SeverityWarning, e.Severity)
	assert.Equal(t, "store gone", e.CauseText)
	assert.Empty(t, inst.persistedSrc, "left behind, so the throttle retries")
	assert.Equal(t, "earlier", inst.status)

	inst.persistDone, inst.persistErr = true, nil
	inst.drainAsync()
	assert.True(t, inst.board().Snapshot().Empty())
	assert.Equal(t, "hello", inst.persistedSrc)
}

// A failed send is an event: it stays until dismissed, lets the earlier
// note go, and a repeat counts instead of adding a row.
func TestFailedSendIsAnEventUntilDismissed(t *testing.T) {
	inst := &App{status: "earlier"}
	for range 2 {
		inst.sendDone, inst.sendErr, inst.sendGesture = true, errors.New("dial tcp: refused"), "send to play"
		inst.drainAsync()
	}
	e := worstOf(t, inst, sourceSend)
	assert.Equal(t, codeSendFailed, e.Code)
	assert.Equal(t, problems.LifeEvent, e.Life)
	assert.EqualValues(t, 2, e.Count)
	assert.NotContains(t, e.Message, "refused", "the sentence is plain; the cause is verbatim")
	assert.Empty(t, inst.status)
	require.True(t, inst.board().Dismiss(e.Id))
	assert.True(t, inst.board().Snapshot().Empty())
}
