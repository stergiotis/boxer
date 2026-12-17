package chat

import (
	"context"
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/llm/openaichat"
)

func TestAReadingNamesTheTimeAndBothDurations(t *testing.T) {
	zone := time.FixedZone("", 3600)
	now := time.Date(2026, 12, 5, 16, 40, 12, 700e6, zone)
	r := readingAt(now, now.Add(-(time.Hour + 4*time.Minute + 12*time.Second)), now.Add(-(6*time.Minute + 2*time.Second + 300*time.Millisecond)), 6*time.Minute, 0, 0, 0)
	assert.Equal(t, clockReading{Now: "2026-12-05T16:40:12+01:00", Weekday: "Saturday", Conversation: "1h4m12s", Turn: "6m2s"}, r)
	r = readingAt(now, time.Time{}, now.Add(time.Minute), 0, 0, 0, 0)
	assert.Equal(t, "0s", r.Conversation, "no beginning, no time")
	assert.Equal(t, "0s", r.Turn, "a beginning ahead of the clock reads as no time")
	r = readingAt(now, now, now, 6*time.Minute+2500*time.Millisecond, 45*time.Minute, 150, 200)
	assert.Equal(t, [3]int{150, 200, 50}, [3]int{r.RoundsUsed, r.RoundsLimit, r.RoundsLeft})
	assert.Equal(t, "45m0s", r.TurnBudget)
	assert.Equal(t, "6m2s", r.TurnWorking)
	assert.Equal(t, "38m57s", r.TurnLeft)
	r = readingAt(now, now.Add(-12*time.Minute), now.Add(-12*time.Minute), 9*time.Minute, 45*time.Minute, 0, 0)
	assert.Equal(t, [3]string{"12m0s", "9m0s", "36m0s"}, [3]string{r.Turn, r.TurnWorking, r.TurnLeft}, "a turn that waited has worked less than it has taken")
	r = readingAt(now, now, now, time.Hour, 45*time.Minute, 0, 0)
	assert.Equal(t, "0s", r.TurnLeft, "a budget used up has nothing left")
}

// The clock is the profile's: off leaves the fingerprint as it was although
// the registry holds the tool, on changes it.
func TestTheClockIsALimitOfTheProfile(t *testing.T) {
	p := defaultProfile()
	require.False(t, p.Clock, "off unless the host sets it")
	require.Contains(t, p.Tools, clockToolName)
	require.NoError(t, p.Validate())
	off := p.Fingerprint()
	p.Clock = true
	require.NoError(t, p.Validate())
	assert.NotEqual(t, off, p.Fingerprint())
	assert.Equal(t, "true", p.fields()["clock"])
	p.Clock = false
	assert.Equal(t, off, p.Fingerprint())
}

// With the clock on the model is offered read_clock, and a call answers the
// system time, the conversation's duration and the turn's.
func TestTheModelReadsTheClock(t *testing.T) {
	p := defaultProfile()
	p.Clock = true
	setProfileForTest(t, p)
	scripted := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("c1", clockToolName, `{}`),
		{Content: "It is late.", FinishReason: "stop"},
	}}
	// The turn is 6 minutes old when the model's first call returns.
	model := &agingModel{scriptedModel: scripted, age: []time.Duration{6 * time.Minute}}
	coord, cli, req := elapsedRig(t, model)
	model.coord = coord
	before := time.Now()
	res, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	assert.Equal(t, "It is late.", res.final.Content)
	require.Len(t, scripted.seen, 2)
	assert.Contains(t, toolNames(scripted.seen[0].Tools), clockToolName)
	msgs := scripted.seen[1].Messages
	last := msgs[len(msgs)-1]
	require.Equal(t, openaichat.ChatRoleTool, last.Role)
	var r clockReading
	require.NoError(t, json.Unmarshal([]byte(last.Content), &r), last.Content)
	now, err := time.Parse(time.RFC3339, r.Now)
	require.NoError(t, err)
	assert.WithinDuration(t, before, now, time.Minute)
	assert.Equal(t, now.Weekday().String(), r.Weekday)
	turn, err := time.ParseDuration(r.Turn)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, turn, 6*time.Minute)
	assert.Less(t, turn, 7*time.Minute)
	conversation, err := time.ParseDuration(r.Conversation)
	require.NoError(t, err)
	assert.Less(t, conversation, time.Minute, "the conversation's first entry was just written")
	assert.Empty(t, r.TurnBudget, "no budget, none read")
	assert.Equal(t, coord.roundLimit(), r.RoundsLimit)
	assert.Equal(t, 0, r.RoundsUsed, "read in the turn's first round")
	// The turn started with a note of the time, after the person's message.
	var opening []string
	for _, m := range scripted.seen[0].Messages {
		if m.Role == openaichat.ChatRoleSystem && strings.HasPrefix(m.Content, "It is ") {
			opening = append(opening, m.Content)
		}
	}
	require.Len(t, opening, 1)
	assert.Contains(t, opening[0], now.Weekday().String())
	assert.NotContains(t, opening[0], "The turn before", "the conversation's first turn")
}

// Without the clock the tool is not offered, and a call to it is not taken.
func TestWithoutTheClockTheToolIsNotOffered(t *testing.T) {
	scripted := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("c1", clockToolName, `{}`),
		{Content: "I cannot tell.", FinishReason: "stop"},
	}}
	coord, cli, req := elapsedRig(t, scripted)
	_, err := runTurn(context.Background(), cli, coord, req, nil)
	require.NoError(t, err)
	require.Len(t, scripted.seen, 2)
	assert.NotContains(t, toolNames(scripted.seen[0].Tools), clockToolName)
	msgs := scripted.seen[1].Messages
	last := msgs[len(msgs)-1]
	require.Equal(t, openaichat.ChatRoleTool, last.Role)
	assert.NotContains(t, last.Content, `"now"`)
}
