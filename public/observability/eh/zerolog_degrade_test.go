package eh

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A stack whose facts disagree on a frame is dropped, not fatal: the
// error's messages are logged without it, under a marker.
func TestInconsistentStackIsDroppedWithAMarker(t *testing.T) {
	g := newGatherFactsAndStacks()
	g.stacks = append(g.stacks, StackTrace{{PC: 1, File: "a.go", Line: 1, Function: "pkg.f"}})
	g.stackRepresentations = append(g.stackRepresentations, nil)
	g.perStackFacts = append(g.perStackFacts, [][]*errorFact{{
		{Msg: "outer", framePC: 1, Id: 0},
		{Msg: "inner", framePC: 2, Id: 1},
	}})
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	logger.Log().Object("error", g).Send()
	rec := decodeZerologRecord(t, buf.Bytes())
	errObj, ok := rec["error"].(map[string]any)
	require.True(t, ok, "expected error map")
	assert.Equal(t, true, errObj[StackDroppedFieldName])
	streams, _ := errObj["streams"].([]any)
	require.Len(t, streams, 1)
	noStackMap, _ := streams[0].(map[string]any)
	_, hasNoStack := noStackMap["no-stack"]
	assert.True(t, hasNoStack)
	out := buf.String()
	assert.Contains(t, out, "outer")
	assert.Contains(t, out, "inner")
	assert.NotContains(t, out, "stack-0")
	assert.NotContains(t, out, "a.go")
}

func TestConsistentStackHasNoMarker(t *testing.T) {
	var buf bytes.Buffer
	logger := zerolog.New(&buf)
	logger.Log().Object("error", MarshalError(Errorf("x: %w", New("y"))).(*gatherFactsAndStacks)).Send()
	rec := decodeZerologRecord(t, buf.Bytes())
	errObj, ok := rec["error"].(map[string]any)
	require.True(t, ok, "expected error map")
	_, dropped := errObj[StackDroppedFieldName]
	assert.False(t, dropped)
	streams, _ := errObj["streams"].([]any)
	require.NotEmpty(t, streams)
	s0, _ := streams[0].(map[string]any)
	_, hasStack0 := s0["stack-0"]
	assert.True(t, hasStack0)
}

func TestGoRootOfThisBinaryNeedsNoTool(t *testing.T) {
	root := goRootOfThisBinary()
	if root == "" {
		t.Skip("built with -trimpath: no GOROOT in the binary's frames")
	}
	require.True(t, strings.HasPrefix(root, "/"), root)
}
