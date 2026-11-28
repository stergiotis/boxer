package projection

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
)

func TestTheNotificationLaw(t *testing.T) {
	ext := agentrun.Label{Level: agentrun.LevelExternal, Tier: agentrun.TierAmber}
	ok := []agentrun.Entry{
		{Ordinal: 1, Kind: agentrun.KindNotified, Key: "n1", Name: "jobs/job_finished", Body: "{}", Label: ext},
		{Ordinal: 2, Kind: agentrun.KindNote, Key: "n1", Name: NotificationNoteName, Body: "…", Label: ext},
	}
	assert.Empty(t, CheckNotifications(ok))
	assert.Len(t, CheckNotifications([]agentrun.Entry{ok[1]}), 1, "a note with no notified entry before it")
	lower := ok[1]
	lower.Label = agentrun.Label{Level: agentrun.LevelExternal}
	assert.Len(t, CheckNotifications([]agentrun.Entry{ok[0], lower}), 1, "a note under a lower label")
	before := []agentrun.Entry{{Ordinal: 1, Kind: agentrun.KindNote, Key: "n1", Name: NotificationNoteName}, {Ordinal: 2, Kind: agentrun.KindNotified, Key: "n1"}}
	assert.Len(t, CheckNotifications(before), 1, "the note precedes the arrival")
}
