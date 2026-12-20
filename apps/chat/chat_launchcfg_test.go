package chat

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/apps/chat/launchcfg"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

func TestAHandedOverQuestionWaitsInTheComposer(t *testing.T) {
	inst := newApp()
	raw, err := buscodec.Encode(launchcfg.ChatLaunch{Draft: "Explain these alerts.", Text: "# Alerts\n\none\n", TextName: "alerts.md", Lane: llm.RouteNear})
	require.NoError(t, err)
	require.NoError(t, inst.handOver(raw))

	assert.Contains(t, inst.draft, "Explain these alerts.")
	assert.Contains(t, inst.draft, "text-1.md (alerts.md)", "the draft names the text as the model sees it")
	assert.True(t, inst.artefact, "the text needs the artefact")
	texts := inst.conv.art.headTexts()
	require.Len(t, texts, 1)
	assert.Equal(t, "# Alerts\n\none\n", texts[0].text)
	assert.Equal(t, llm.RouteNear, inst.conv.boundLane)
	assert.Equal(t, llm.RouteNear, inst.fixedLane())
	assert.Nil(t, inst.pending, "nothing is sent")
	assert.False(t, inst.conv.started)
}

func TestAHandOverWithoutTextLeavesTheArtefactAlone(t *testing.T) {
	inst := newApp()
	was := inst.artefact
	require.NoError(t, inst.adoptLaunch(launchcfg.ChatLaunch{Draft: "hello"}))
	assert.Equal(t, "hello", inst.draft)
	assert.Equal(t, was, inst.artefact)
	assert.Empty(t, inst.conv.boundLane)
}

func TestAHandOverOfAnUnknownLaneFailsTheMount(t *testing.T) {
	inst := newApp()
	require.Error(t, inst.adoptLaunch(launchcfg.ChatLaunch{Draft: "x", Lane: "middle"}))
	require.Error(t, inst.handOver([]byte{0xff, 0x00}), "bytes that do not decode")
	assert.NoError(t, inst.handOver(nil), "a plain open")
}

func TestABoundLaneBindsOverThePersonsAndUnderTheChatlets(t *testing.T) {
	q := harness.LaneQuestion{Purpose: lanePurposeTurn, Lanes: []harness.LaneView{
		{Id: llm.RouteNear, Configured: true, Local: true, Clears: true}, {Id: llm.RouteFar, Configured: true, Clears: true}}}
	lane, by, _, err := resolveLane(nil, llm.RouteNear, llm.RouteFar, harness.LaneRuleNear, q)
	require.NoError(t, err)
	assert.Equal(t, llm.RouteNear, lane)
	assert.Equal(t, laneByLaunch, by)

	lane, by, _, err = resolveLane(&Preset{Lane: llm.RouteFar}, llm.RouteNear, "", harness.LaneRuleNear, q)
	require.NoError(t, err)
	assert.Equal(t, llm.RouteFar, lane)
	assert.Equal(t, laneByChatlet, by)

	two := llm.Description{Configured: true, Lanes: []llm.LaneDescription{{Id: llm.RouteNear, Configured: true}, {Id: llm.RouteFar, Configured: true}}}
	options, fixed := laneOptions(two, nil, llm.RouteNear, harness.LaneRuleNear)
	assert.Empty(t, options, "the person is offered no other lane")
	assert.Contains(t, fixed, "set by the app that started this conversation")
}

func TestOnlyThePlainChatTakesAHandedOverQuestion(t *testing.T) {
	assert.Equal(t, launchcfg.Kind, manifest.LaunchKind)
	assert.Equal(t, launchcfg.AppId, string(ManifestId))
	assert.Empty(t, BaseManifest().LaunchKind, "a chatlet decides what it starts with")
}
