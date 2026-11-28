package chatlet

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/chat"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
)

// consumerRule is a lane rule a consuming repository registers from its own
// wiring site, without editing apps/chat (ADR-0410 §SD7): every turn to
// far. TestMain registers it before the chat builds its profile, and
// selects it for chatlets alone.
const consumerRule = "consumer-every-turn-far"

func TestMain(m *testing.M) {
	if err := harness.RegisterLaneRule(consumerRule, func(q harness.LaneQuestion) (harness.LaneAnswer, error) {
		return harness.LaneAnswer{Lane: llm.RouteFar, Reason: "the consumer sends " + q.Purpose + " to far"}, nil
	}); err != nil {
		panic(err)
	}
	_ = os.Setenv(chat.ChatletLaneRuleEnv.Spec().Name, consumerRule)
	_ = os.Unsetenv(chat.LaneRuleEnv.Spec().Name)
	os.Exit(m.Run())
}

func twoLanesQuestion() harness.LaneQuestion {
	return harness.LaneQuestion{Purpose: "chat/turn", Lanes: []harness.LaneView{
		{Id: llm.RouteNear, Configured: true, Local: true, Clears: true}, {Id: llm.RouteFar, Configured: true, Clears: true}}}
}

func TestLane_aConsumersRuleIsChosenForAChatletAndNotForThePlainChat(t *testing.T) {
	p, err := ParseDocSource("b", "example.md", []byte(validDoc), testTopics)
	require.NoError(t, err)
	assert.Equal(t, consumerRule, chat.LaneRuleFor(true))
	assert.Equal(t, harness.LaneRuleNear, chat.LaneRuleFor(false))

	lane, by, reason, err := chat.ResolveLane(&p, "", chat.LaneRuleFor(true), twoLanesQuestion())
	require.NoError(t, err)
	assert.Equal(t, llm.RouteFar, lane)
	assert.Equal(t, "rule:"+consumerRule, by)
	assert.Contains(t, reason, "the consumer sends chat/turn to far")

	lane, by, _, err = chat.ResolveLane(nil, "", chat.LaneRuleFor(false), twoLanesQuestion())
	require.NoError(t, err)
	assert.Equal(t, llm.RouteNear, lane, "the plain chat keeps the near rule")
	assert.Equal(t, "rule:near", by)
}

func TestLane_aPinParsesAndBindsOverThePersons(t *testing.T) {
	for _, pin := range []string{"near", "far"} {
		doc := strings.Replace(validDoc, "rounds: 12", "rounds: 12\nlane: "+pin, 1)
		p, err := ParseDocSource("b", "example.md", []byte(doc), testTopics)
		require.NoError(t, err, pin)
		assert.Equal(t, pin, p.Lane)
		other := map[string]string{"near": "far", "far": "near"}[pin]
		lane, by, _, err := chat.ResolveLane(&p, other, chat.LaneRuleFor(true), twoLanesQuestion())
		require.NoError(t, err)
		assert.Equal(t, pin, lane, "the document's pin binds over the person's")
		assert.Equal(t, "pin:chatlet", by)
		_, err = chat.NewPreset(p)
		require.NoError(t, err)
	}
	p, err := ParseDocSource("b", "example.md", []byte(validDoc), testTopics)
	require.NoError(t, err)
	assert.Empty(t, p.Lane, "absent pins none")

	for _, bad := range []string{"mid", "Far", "true", `""`} {
		doc := strings.Replace(validDoc, "rounds: 12", "rounds: 12\nlane: "+bad, 1)
		_, err = ParseDocSource("b", "example.md", []byte(doc), testTopics)
		require.Error(t, err, bad)
		assert.Contains(t, err.Error(), "must be near or far", bad)
	}
}

func TestSubruns_onBoundedAndRefused(t *testing.T) {
	p, err := ParseDocSource("b", "example.md", []byte(validDoc), testTopics)
	require.NoError(t, err)
	assert.Nil(t, p.Subruns, "absent is off")
	doc := strings.Replace(validDoc, "rounds: 12", "rounds: 12\nsubruns: {max: 1, rounds: 4, lane: near, artefact: write, tools: [artefact_read, artefact_edit]}", 1)
	p, err = ParseDocSource("b", "example.md", []byte(doc), testTopics)
	require.NoError(t, err)
	require.NotNil(t, p.Subruns)
	assert.Equal(t, chat.SubrunsPreset{Max: 1, Rounds: 4, Lane: "near", Artefact: "write", Tools: []string{"artefact_read", "artefact_edit"}}, *p.Subruns)
	for bad, want := range map[string]string{
		"subruns: {speed: 3}":          "unknown key speed",
		"subruns: {max: 99}":           "above the profile's limit",
		"subruns: {lane: mid}":         "must be near or far",
		"subruns: {tools: [ask_user]}": "no tool a sub-run may have",
		"subruns: {artefact: delete}":  "read or write",
	} {
		_, err = ParseDocSource("b", "example.md", []byte(strings.Replace(validDoc, "rounds: 12", "rounds: 12\n"+bad, 1)), testTopics)
		require.Error(t, err, bad)
		assert.Contains(t, err.Error(), want, bad)
	}
}

func TestTools_narrowAndJoinTheDigest(t *testing.T) {
	plain, err := ParseDocSource("b", "example.md", []byte(validDoc), testTopics)
	require.NoError(t, err)
	doc := strings.Replace(validDoc, "rounds: 12", "rounds: 12\ntools: [artefact_read, describe_app]", 1)
	p, err := ParseDocSource("b", "example.md", []byte(doc), testTopics)
	require.NoError(t, err)
	assert.Equal(t, []string{"artefact_read", "describe_app"}, p.Tools)
	assert.NotEqual(t, chat.PresetDigest(&plain), chat.PresetDigest(&p), "the tools join the preset's digest")
	_, err = ParseDocSource("b", "example.md", []byte(strings.Replace(validDoc, "rounds: 12", "rounds: 12\ntools: [teleport]", 1)), testTopics)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "names no tool of the chat's", "it cannot add a tool")
}

// The example document turns sub-runs on, with the artefact as the notes
// the conversation and its sub-runs share.
func TestReviewInParts_turnsSubrunsOnOverTheArtefact(t *testing.T) {
	var found bool
	for _, b := range snapshotBooks() {
		presets, errs := parseBook(b)
		require.Empty(t, errs)
		for _, p := range presets {
			if !strings.HasSuffix(string(p.Manifest.Id), "/review-notes") {
				continue
			}
			found = true
			require.NotNil(t, p.Subruns)
			assert.Equal(t, "write", p.Subruns.Artefact)
			assert.True(t, p.Artefact)
			assert.Contains(t, p.System, "subrun tool")
			_, err := chat.NewPreset(p)
			require.NoError(t, err)
		}
	}
	assert.True(t, found)
}
