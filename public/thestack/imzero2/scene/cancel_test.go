package scene

import (
	"bufio"
	"context"
	"crypto/sha1" //nolint:gosec // RFC 6455 handshake, not a security primitive
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
)

// deafCarrier greets a client and answers nothing it asks.
func deafCarrier(t *testing.T) (url string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11")) //nolint:gosec // see above
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
			"Sec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n")
		hello, err := proto.Marshal(&carrierclient.SessionControl{Control: &carrierclient.SessionControl_Hello{Hello: &carrierclient.SessionHello{}}})
		if err != nil || len(hello) > 124 {
			return
		}
		const sessionMessage = 0x03
		_, _ = rw.Write(append([]byte{0x82, byte(len(hello) + 1), sessionMessage}, hello...))
		_ = rw.Flush()
		_, _ = io.Copy(io.Discard, bufio.NewReader(conn))
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
}

// A trace waiting for something that does not come ends when the session's
// context does, not at the end of its own timeout.
func TestCancellingEndsARunningTrace(t *testing.T) {
	client, err := carrierclient.Connect(carrierclient.Config{URL: deafCarrier(t), Logger: zerolog.Nop()})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	s := &Session{Client: client, opts: Options{Ctx: ctx, Timeout: time.Minute, Logger: zerolog.Nop()}}
	s.watch(ctx)
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	err = s.Run([]carrierclient.Step{{Do: "wait", Name: "Never"}})
	require.ErrorIs(t, err, context.Canceled)
	assert.Less(t, time.Since(start), 5*time.Second)
}
