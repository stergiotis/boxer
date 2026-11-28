package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
)

// problemText is the worst record's message, "" with nothing on the board.
func (inst *App) problemText() (s string) {
	snap := inst.problems.Snapshot()
	if snap.Empty() {
		return ""
	}
	return snap.Entries[0].Message
}

// problem is the board's record with code, if there is one.
func (inst *App) problem(code string) (e problems.Entry, ok bool) {
	for _, e = range inst.problems.Snapshot().Entries {
		if e.Code == code {
			return e, true
		}
	}
	return problems.Entry{}, false
}

// A failed action is an event on the board: its message names the action,
// its cause is the error, it stays across a later success, and a dismiss
// takes it off.
func TestAFailedActionIsAnEventUntilDismissed(t *testing.T) {
	inst := appOver(t, &fakeModel{}, agentrun.NewMemStore())
	require.True(t, inst.runAction("chat-copy", "copy the answer", func(ctx context.Context) (string, error) {
		return "", errors.New("the clipboard is gone")
	}, nil))
	var e problems.Entry
	require.Eventually(t, func() bool {
		inst.drain()
		var ok bool
		e, ok = inst.problem("copy_failed")
		return ok
	}, 5*time.Second, 5*time.Millisecond)
	assert.Equal(t, problems.LifeEvent, e.Life)
	assert.Equal(t, problems.SeverityError, e.Severity)
	assert.Equal(t, sourceAction, e.Source)
	assert.Equal(t, "Could not copy the answer.", e.Message)
	assert.Contains(t, e.CauseText, "the clipboard is gone")
	_, shown := inst.noteShown()
	assert.False(t, shown, "the failure is not also an outcome note")

	require.True(t, inst.runAction("chat-copy", "copy the answer", func(ctx context.Context) (string, error) { return "copied", nil }, nil))
	require.Eventually(t, func() bool { inst.drain(); return inst.note.text == "copied" }, 5*time.Second, 5*time.Millisecond)
	_, still := inst.problem("copy_failed")
	assert.True(t, still, "a later success does not clear an event")
	assert.True(t, inst.problems.Dismiss(e.Id))
	assert.True(t, inst.problems.Snapshot().Empty())
}

// The conversation's own state is a condition, re-stated each frame: it
// goes when its cause does, and cannot be dismissed.
func TestTheConversationsConditionsFollowItsState(t *testing.T) {
	inst := appOn(t, &fakeModel{})
	inst.syncProblems()
	assert.True(t, inst.problems.Snapshot().Empty())

	inst.conv.ended = `the stop "done" fired`
	inst.syncProblems()
	e, ok := inst.problem("conversation_ended")
	require.True(t, ok)
	assert.Equal(t, problems.LifeCondition, e.Life)
	assert.True(t, strings.Contains(e.Message, `the stop "done" fired`))
	assert.False(t, inst.problems.Dismiss(e.Id), "a condition is not dismissed")

	inst.conv.ended = ""
	inst.syncProblems()
	assert.True(t, inst.problems.Snapshot().Empty(), "it goes with its cause")

	inst.answered, inst.model.Configured, inst.model.Reason = true, false, "no endpoint is set"
	inst.syncProblems()
	e, ok = inst.problem("no_model")
	require.True(t, ok)
	assert.Contains(t, e.Message, "no endpoint is set")
}
