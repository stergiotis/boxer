package carrierclient

import (
	"bufio"
	"context"
	"net"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestIdleAnswersPingsAndReturnsWhenTheTimeIsUp(t *testing.T) {
	// A trace's `sleep` must keep servicing the socket: the carrier pings an
	// idle peer and reaps one whose pong never comes.
	ws, server := pipeConn(t)
	c := &Client{ws: ws, log: zerolog.Nop()}
	go func() {
		time.Sleep(50 * time.Millisecond)
		serverFrame(t, server, true, opPing, []byte("hb"))
	}()
	pong := make(chan string, 1)
	go func() {
		br := bufio.NewReader(server)
		opcode, echoed := readClientFrame(t, br)
		assert.Equal(t, opPong, opcode)
		pong <- string(echoed)
	}()
	start := time.Now()
	require.NoError(t, c.Idle(300*time.Millisecond))
	elapsed := time.Since(start)
	assert.GreaterOrEqual(t, elapsed, 300*time.Millisecond, "idles for the whole duration")
	assert.Less(t, elapsed, 2*time.Second)
	assert.Equal(t, "hb", <-pong, "the ping was answered during the pause")
}

func TestIdleReportsAClosedConnection(t *testing.T) {
	ws, server := pipeConn(t)
	c := &Client{ws: ws, log: zerolog.Nop()}
	go serverFrame(t, server, true, opClose, nil)
	err := c.Idle(time.Second)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "closed")
}

func TestReadBinaryTimeoutBetweenFramesLeavesTheStreamUsable(t *testing.T) {
	// The idle path relies on an expiry between frames consuming nothing: the
	// next read must still parse the next frame from its first byte.
	ws, server := pipeConn(t)
	_, err := ws.readBinary(time.Now().Add(50 * time.Millisecond))
	require.ErrorIs(t, err, errIdleTimeout)
	assert.True(t, os.IsTimeout(err), "still a timeout for callers that treat any expiry as failure")
	go serverFrame(t, server, true, opBinary, []byte("after"))
	got, err := ws.readBinary(time.Now().Add(2 * time.Second))
	require.NoError(t, err)
	assert.Equal(t, "after", string(got))
}

func TestSettleBeforeOnlyForObservations(t *testing.T) {
	assert.True(t, settleBefore("capture"))
	assert.True(t, settleBefore("tree"))
	for _, do := range []string{"click", "sleep", "wait", "note", "type", "drag"} {
		assert.False(t, settleBefore(do), do)
	}
}

func TestReadBinaryFinishesAFrameThatOutlivesTheDeadline(t *testing.T) {
	// The deadline bounds the wait for a frame, not the frame. A short idle
	// pause that expires while a large video chunk is still arriving must not
	// truncate it: that leaves the stream mid-frame and the connection dead.
	ws, server := pipeConn(t)
	payload := []byte("a frame that arrives in two halves")
	go func() {
		frame := append([]byte{0x80 | opBinary, byte(len(payload))}, payload...)
		_, _ = server.Write(frame[:8])
		time.Sleep(200 * time.Millisecond)
		_, _ = server.Write(frame[8:])
	}()
	got, err := ws.readBinary(time.Now().Add(60 * time.Millisecond))
	require.NoError(t, err)
	assert.Equal(t, string(payload), string(got))
}

func TestTreeAndCaptureFailFastOnPassiveRoster(t *testing.T) {
	sendPassiveRoster := func(t *testing.T, server interface{ Write([]byte) (int, error) }) {
		t.Helper()
		body, err := proto.Marshal(&SessionControl{
			Control: &SessionControl_Roster{Roster: &Roster{
				Count:   2,
				YouRole: Role_ROLE_PASSIVE,
			}},
		})
		require.NoError(t, err)
		payload := append([]byte{prefixSession}, body...)
		serverFrame(t, server, true, opBinary, payload)
	}

	t.Run("Tree", func(t *testing.T) {
		ws, server := pipeConn(t)
		c := &Client{ws: ws, log: zerolog.Nop()}
		go func() {
			br := bufio.NewReader(server)
			_, _ = readClientFrame(t, br)
			sendPassiveRoster(t, server)
		}()
		start := time.Now()
		_, err := c.Tree(5 * time.Second)
		require.ErrorIs(t, err, ErrPassiveSession)
		assert.Less(t, time.Since(start), time.Second, "must fail immediately on passive roster, not wait for timeout")
	})

	t.Run("Capture", func(t *testing.T) {
		ws, server := pipeConn(t)
		c := &Client{ws: ws, log: zerolog.Nop()}
		go func() {
			br := bufio.NewReader(server)
			_, _ = readClientFrame(t, br)
			sendPassiveRoster(t, server)
		}()
		start := time.Now()
		_, err := c.Capture("shot", false, false, 5*time.Second)
		require.ErrorIs(t, err, ErrPassiveSession)
		assert.Less(t, time.Since(start), time.Second, "must fail immediately on passive roster, not wait for timeout")
	})
}

// rosterFrame is the session message that gives this client its role.
func rosterFrame(t *testing.T, role Role) []byte {
	t.Helper()
	body, err := proto.Marshal(&SessionControl{Control: &SessionControl_Roster{Roster: &Roster{Count: 2, YouRole: role}}})
	require.NoError(t, err)
	return append([]byte{prefixSession}, body...)
}

// A passive client that the host has made active since is told so by a message
// nothing has read yet; the next operation reads it before refusing.
func TestAPassiveClientSeesThatItWasMadeActive(t *testing.T) {
	ws, server := pipeConn(t)
	c := &Client{ws: ws, log: zerolog.Nop(), roster: &Roster{YouRole: Role_ROLE_PASSIVE}}
	go serverFrame(t, server, true, opBinary, rosterFrame(t, Role_ROLE_ACTIVE))
	require.NoError(t, c.refreshActive())

	// Nothing on its way: refused, and soon.
	c.roster = &Roster{YouRole: Role_ROLE_PASSIVE}
	start := time.Now()
	require.ErrorIs(t, c.refreshActive(), ErrPassiveSession)
	assert.Less(t, time.Since(start), time.Second)
}

// Cancelling ends a connect that waits on a peer which accepts and says
// nothing, in the handshake as well as after it.
func TestConnectIsCancelledDuringTheHandshake(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = l.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	start := time.Now()
	_, err = ConnectContext(ctx, Config{URL: "ws://" + l.Addr().String() + "/ws", DialTimeout: 30 * time.Second, Logger: zerolog.Nop()})
	require.ErrorIs(t, err, context.Canceled)
	assert.Less(t, time.Since(start), 5*time.Second)
}
