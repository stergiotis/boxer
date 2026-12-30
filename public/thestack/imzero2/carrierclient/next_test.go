package carrierclient

import (
	"io"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func carrierFrame(t *testing.T, prefix byte, msg proto.Message) []byte {
	t.Helper()
	body, err := proto.Marshal(msg)
	require.NoError(t, err)
	return append([]byte{prefix}, body...)
}

func TestNextReturnsVideoAndControlInOrder(t *testing.T) {
	ws, server := pipeConn(t)
	c := &Client{ws: ws, log: zerolog.Nop()}
	video := carrierFrame(t, prefixVideo, &VideoChunk{FrameIndex: 7, Keyframe: true, Data: []byte("au")})
	hello := carrierFrame(t, prefixSession, &SessionControl{Control: &SessionControl_Hello{Hello: &SessionHello{WidthPx: 800, Codec: "vp09.00.10.08"}}})
	go func() {
		serverFrame(t, server, true, opBinary, hello)
		serverFrame(t, server, true, opBinary, video)
		serverFrame(t, server, true, opBinary, []byte{4, 1, 2}) // a mesh frame
		serverFrame(t, server, true, opClose, nil)
	}()
	msg, err := c.Next(time.Second)
	require.NoError(t, err)
	require.NotNil(t, msg.Control)
	assert.Nil(t, msg.Video)
	assert.Equal(t, uint32(800), c.Hello().GetWidthPx(), "the client keeps the newest hello")

	msg, err = c.Next(time.Second)
	require.NoError(t, err)
	assert.Nil(t, msg.Control)
	assert.Equal(t, uint64(7), msg.Video.GetFrameIndex())
	assert.True(t, msg.Video.GetKeyframe())
	assert.Equal(t, "au", string(msg.Video.GetData()))

	msg, err = c.Next(time.Second)
	require.NoError(t, err)
	assert.Equal(t, Message{}, msg, "neither, for what this client does not read")

	_, err = c.Next(time.Second)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrSilent)
}

func TestNextTellsAQuietHostFromADeadOne(t *testing.T) {
	ws, server := pipeConn(t)
	c := &Client{ws: ws, log: zerolog.Nop()}
	go func() { _, _ = io.Copy(io.Discard, server) }() // the pongs
	const silence = 200 * time.Millisecond
	go func() {
		for range 10 {
			time.Sleep(silence / 4)
			serverFrame(t, server, true, opPing, nil)
		}
	}()
	start := time.Now()
	_, err := c.Next(silence)
	require.ErrorIs(t, err, ErrSilent)
	assert.Greater(t, time.Since(start), 5*silence/2, "pings count as life")
}
