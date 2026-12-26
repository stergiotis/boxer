package chat

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/llm"
	"github.com/stergiotis/boxer/public/thestack/imzero2/scene"
)

// TestCoordinatorAppletSceneAndScriptParse verifies that the ADR-0274 M4
// coordinator-over-applet scene document and its scripted model trace parse
// cleanly in the default lane.
func TestCoordinatorAppletSceneAndScriptParse(t *testing.T) {
	const scenePath = "scenes/chat-coordinator-applet.scene.md"
	src, err := os.ReadFile(scenePath)
	require.NoError(t, err)
	doc, err := scene.ParseDoc(scenePath, src)
	require.NoError(t, err)
	assert.Equal(t, "chat", doc.Spec.Launch)
	assert.Equal(t, "apps/chat/scenes/chat-coordinator-applet.script.jsonl", doc.Spec.Env["BOXER_LLM_SCRIPT"])
	assert.NotEmpty(t, doc.Steps)

	script, err := llm.LoadScript("scenes/chat-coordinator-applet.script.jsonl")
	require.NoError(t, err)
	require.NotNil(t, script)
}
