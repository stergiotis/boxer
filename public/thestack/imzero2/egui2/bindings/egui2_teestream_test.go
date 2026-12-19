package bindings_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/egui2test"
)

func TestTeeStream_NonEmptyBufferReplaysOnlyNewMessages(t *testing.T) {
	stream, reset := egui2test.InstallRecording()
	t.Cleanup(reset)

	var buf bytes.Buffer
	// Pre-populate buf with a bogus framed prefix that must NOT be replayed.
	prefix := make([]byte, 8)
	binary.LittleEndian.PutUint32(prefix[0:4], 4)
	copy(prefix[4:8], []byte{0xde, 0xad, 0xbe, 0xef})
	buf.Write(prefix)

	for range c.TeeStream(&buf) {
		c.Label("hello").Send()
	}

	// Only the newly captured Label message should have been sent to the channel.
	sent := stream()
	require.NotEmpty(t, sent)
	assert.NotContains(t, string(sent), string([]byte{0xde, 0xad, 0xbe, 0xef}))
	// Buffer still begins with the original prefix and ends with the new framed message.
	assert.True(t, bytes.HasPrefix(buf.Bytes(), prefix))
	assert.Greater(t, buf.Len(), len(prefix))
}

func TestStartServersideFramePreservesBaseSalt(t *testing.T) {
	reset := egui2test.Install()
	t.Cleanup(reset)

	state := c.NewApplicationState()
	state.GetIdStack().SetBaseSalt(0xbeef)
	want := state.GetIdStack().PrepareStr("topbar").Derive()

	state.StartServersideFrame()
	got := state.GetIdStack().PrepareStr("topbar").Derive()
	assert.Equal(t, want, got, "StartServersideFrame must not overwrite baseSalt with 0")
}
