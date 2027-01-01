package carrierwatch

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/videodecode"
)

// peer is the host's end of one connection.
type peer struct {
	t    *testing.T
	conn net.Conn
	// caps gets what receive reads about the viewer's decoders, if set.
	caps chan<- *carrierclient.DecodeCapabilities
}

func (inst peer) frame(opcode byte, payload []byte) {
	head := []byte{0x80 | opcode, 127}
	head = binary.BigEndian.AppendUint64(head, uint64(len(payload)))
	_, _ = inst.conn.Write(append(head, payload...)) // the client may have left
}

func (inst peer) send(prefix byte, msg proto.Message) {
	body, err := proto.Marshal(msg)
	if assert.NoError(inst.t, err) {
		inst.frame(2, append([]byte{prefix}, body...))
	}
}

func (inst peer) hello(codec string, w int, h int) {
	inst.send(3, &carrierclient.SessionControl{Control: &carrierclient.SessionControl_Hello{Hello: &carrierclient.SessionHello{
		WidthPx: uint32(w), HeightPx: uint32(h), PixelsPerPoint: 1, Codec: codec,
	}}})
}

func (inst peer) video(index uint64, keyframe bool, au []byte) {
	inst.send(1, &carrierclient.VideoChunk{FrameIndex: index, Keyframe: keyframe, Data: au})
}

// mesh sends a message of the mesh lane.
func (inst peer) mesh(msg []byte) { inst.frame(2, append([]byte{4}, msg...)) }

// play sends a codec's stored stream under a hello of its own.
func (inst peer) play(hello string) {
	codec, err := videodecode.CodecOf(hello)
	assert.NoError(inst.t, err)
	units, w, h, err := videodecode.TestStream(codec)
	assert.NoError(inst.t, err)
	inst.hello(hello, w, h)
	for i, au := range units {
		inst.video(uint64(i), i == 0, au)
	}
}

// hold reads until the client leaves.
func (inst peer) hold() { _, _ = io.Copy(io.Discard, inst.conn) }

// fakeHost serves the carrier's WebSocket; serve gets each connection with its
// number, from 1, and ends it by returning.
func fakeHost(t *testing.T, serve func(n int, p peer)) (address string, connections *atomic.Int64) {
	t.Helper()
	connections = &atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		conn, _, err := http.NewResponseController(w).Hijack()
		if !assert.NoError(t, err) {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+
			base64.StdEncoding.EncodeToString(sum[:])+"\r\n\r\n")
		serve(int(connections.Add(1)), peer{t: t, conn: conn})
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://"), connections
}

// start runs a watcher until the test ends and checks that it then returns.
func start(t *testing.T, cfg Config) (w *Watcher) {
	t.Helper()
	w, err := New(cfg)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			assert.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("the watcher outlives its context")
		}
	})
	return w
}

func needsFfmpeg(t *testing.T, codecs ...videodecode.CodecE) {
	t.Helper()
	if _, ok := extbin.Ffmpeg.Resolve(); !ok {
		t.Skip("no ffmpeg on this machine")
	}
	for _, codec := range codecs {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		err := videodecode.Trial(ctx, codec, nil)
		cancel()
		if err != nil {
			t.Skipf("this ffmpeg does not decode %s: %v", codec, err)
		}
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	require.Eventually(t, cond, 10*time.Second, 2*time.Millisecond, what)
}

func isBlue(w *Watcher) bool {
	pic, _, ok := w.Picture()
	return ok && pic.Pixels[0]>>8&0xff > 200 && pic.Pixels[0]>>24 < 60
}

func dial(address string) func(ctx context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", address)
	}
}

func TestAFinalErrorEndsTheWatch(t *testing.T) {
	t.Parallel()
	refused, attempts := errors.New("refused"), 0
	w, err := New(Config{
		Open: func(context.Context) (net.Conn, error) {
			attempts++
			if attempts < 2 {
				return nil, errors.New("not now")
			}
			return nil, refused
		},
		Final: func(err error) bool { return errors.Is(err, refused) },
	})
	require.NoError(t, err)
	require.ErrorIs(t, w.Run(t.Context()), refused)
	assert.Equal(t, 2, attempts)
	st := w.Status()
	assert.Equal(t, StateStopped, st.State)
	assert.ErrorIs(t, st.Err, refused)

	_, err = New(Config{})
	assert.Error(t, err)
}

// The last picture of a screen at rest is shown, and stays when the connection
// ends; the next connection continues with higher versions.
func TestWatchesAndConnectsAgain(t *testing.T) {
	t.Parallel()
	needsFfmpeg(t, videodecode.CodecH264)
	drop := make(chan struct{})
	address, _ := fakeHost(t, func(n int, p peer) {
		p.play("")
		if n == 1 {
			<-drop
			return
		}
		p.hold()
	})
	var changes atomic.Int64
	w := start(t, Config{Open: dial(address), OnChange: func() { changes.Add(1) }})
	eventually(t, "the last picture", func() bool { return isBlue(w) })
	st := w.Status()
	assert.Equal(t, StateWatching, st.State)
	assert.Equal(t, videodecode.CodecH264, st.Codec)
	assert.Equal(t, uint64(3), st.Units)
	assert.Equal(t, 128, st.WidthPx)
	assert.NoError(t, st.Err)
	_, before, _ := w.Picture()

	close(drop)
	eventually(t, "the connection's end", func() bool { return w.Status().State == StateLost })
	require.Error(t, w.Status().Err)
	assert.True(t, isBlue(w), "the last picture stays")
	eventually(t, "the second connection", func() bool { st := w.Status(); return st.Connects == 2 && st.State == StateWatching })
	eventually(t, "newer versions", func() bool { _, v, _ := w.Picture(); return v == before+3 })
	assert.Greater(t, changes.Load(), int64(6))
}

func TestAGapStartsOver(t *testing.T) {
	t.Parallel()
	needsFfmpeg(t, videodecode.CodecVP9)
	units, pw, ph, err := videodecode.TestStream(videodecode.CodecVP9)
	require.NoError(t, err)
	address, _ := fakeHost(t, func(n int, p peer) {
		if n == 1 {
			p.hello("vp09.00.10.08", pw, ph)
			p.video(7, false, units[1]) // before any keyframe: ignored
			p.video(8, true, units[0])
			p.video(10, false, units[2])
			p.hold()
			return
		}
		p.play("vp09.00.10.08")
		p.hold()
	})
	w := start(t, Config{Open: dial(address)})
	eventually(t, "the gap", func() bool { return errors.Is(w.Status().Err, ErrGap) })
	eventually(t, "the whole stream", func() bool { return w.Status().Connects == 2 && isBlue(w) })
}

func TestAHelloStartsANewStream(t *testing.T) {
	t.Parallel()
	needsFfmpeg(t, videodecode.CodecH264, videodecode.CodecAV1Hi444)
	step := make(chan struct{})
	address, connections := fakeHost(t, func(_ int, p peer) {
		p.play("")
		<-step
		p.hello("mesh", 64, 64)
		p.mesh(texMsg(0, 1, 1, 0, 0, 1, 1, 1))
		p.mesh(frameMsg([]uint64{1}, map[uint64]string{1: "one"}))
		<-step
		p.play("av01.1.00M.08")
		p.hold()
	})
	w := start(t, Config{Open: dial(address)})
	eventually(t, "H.264", func() bool { return isBlue(w) })
	step <- struct{}{}
	eventually(t, "the meshes", func() bool {
		_, ok := w.Mesh()
		return ok && w.Status().Mesh && w.Status().State == StateWatching
	})
	step <- struct{}{}
	eventually(t, "AV1", func() bool {
		_, v, _ := w.Picture()
		return w.Status().State == StateWatching && v == 6
	})
	assert.Equal(t, videodecode.CodecAV1Hi444, w.Status().Codec)
	assert.False(t, w.Status().Mesh)
	_, ok := w.Mesh()
	assert.False(t, ok, "the meshes are not the screen any more")
	assert.Equal(t, int64(1), connections.Load())
}

func TestRosterIsReported(t *testing.T) {
	t.Parallel()
	address, _ := fakeHost(t, func(_ int, p peer) {
		p.hello("mesh", 64, 64)
		p.send(3, &carrierclient.SessionControl{Control: &carrierclient.SessionControl_Roster{Roster: &carrierclient.Roster{
			YouRole: carrierclient.Role_ROLE_ACTIVE, Count: 2,
		}}})
		p.hold()
	})
	w := start(t, Config{Open: dial(address)})
	eventually(t, "the roster", func() bool { st := w.Status(); return st.Active && st.Viewers == 2 })
}

// A machine that cannot decode ends the watch: connecting again does not help.
func TestNoDecoderEndsTheWatch(t *testing.T) {
	t.Parallel()
	address, connections := fakeHost(t, func(_ int, p peer) { p.play(""); p.hold() })
	w, err := New(Config{Open: dial(address), Decoder: func(context.Context, ...string) (*exec.Cmd, error) {
		return nil, errors.New("not installed")
	}})
	require.NoError(t, err)
	err = w.Run(t.Context())
	require.ErrorIs(t, err, ErrNoDecoder)
	assert.ErrorContains(t, err, "not installed")
	assert.Equal(t, StateStopped, w.Status().State)
	assert.Equal(t, int64(1), connections.Load())
}

// Pings keep a quiet connection; without them it counts as dead.
func TestSilenceIsNotAQuietScreen(t *testing.T) {
	t.Parallel()
	const silence = 300 * time.Millisecond
	stop := make(chan struct{})
	address, connections := fakeHost(t, func(_ int, p peer) {
		p.hello("mesh", 64, 64)
		go p.hold()
		for {
			select {
			case <-stop:
				time.Sleep(3 * silence)
				return
			case <-time.After(silence / 10):
				p.frame(9, nil)
			}
		}
	})
	w := start(t, Config{Open: dial(address), Silence: silence})
	eventually(t, "the connection", func() bool { return w.Status().State == StateWaiting })
	time.Sleep(4 * silence)
	assert.Equal(t, StateWaiting, w.Status().State)
	assert.Equal(t, int64(1), connections.Load())
	close(stop)
	eventually(t, "the silence", func() bool { return errors.Is(w.Status().Err, carrierclient.ErrSilent) })
}

// Pictures that come and go at once do not reset the wait between attempts.
func TestAStreamThatBreaksIsTriedLessAndLess(t *testing.T) {
	t.Parallel()
	needsFfmpeg(t, videodecode.CodecH264)
	at := make(chan time.Time, 8)
	var w *Watcher
	ready := make(chan struct{})
	address, _ := fakeHost(t, func(_ int, p peer) {
		at <- time.Now()
		<-ready
		_, before, _ := w.Picture()
		p.play("")
		eventually(t, "a picture", func() bool { _, v, _ := w.Picture(); return v > before })
	})
	w = start(t, Config{Open: dial(address)})
	close(ready)
	<-at
	second, third := <-at, <-at
	assert.GreaterOrEqual(t, third.Sub(second), 2*firstRetry)
}

// A decoder that says nothing about a stream does not keep it waiting forever.
func TestAStreamWithoutAPictureEnds(t *testing.T) {
	t.Parallel()
	needsFfmpeg(t, videodecode.CodecH264)
	const silence = 300 * time.Millisecond
	address, _ := fakeHost(t, func(_ int, p peer) {
		p.play("")
		go p.hold()
		for range 100 {
			time.Sleep(silence / 10)
			p.frame(9, nil)
		}
	})
	var started atomic.Int64
	w := start(t, Config{Open: dial(address), Silence: silence, Decoder: func(ctx context.Context, args ...string) (*exec.Cmd, error) {
		if started.Add(1) == 1 { // the trial
			return videodecode.Ffmpeg(ctx, args...)
		}
		return exec.CommandContext(ctx, "sleep", "60"), nil
	}})
	eventually(t, "the end", func() bool { return errors.Is(w.Status().Err, ErrNoPicture) })
}

func TestSaneScale(t *testing.T) {
	inf := float32(math.Inf(1))
	for in, want := range map[float32]float32{0: 1, -1: 1, -inf: 1, 1.25: 1.25, 1e-9: 0.25, 1e9: 4, inf: 4} {
		assert.Equal(t, want, saneScale(in), in)
	}
	assert.Equal(t, float32(1), saneScale(float32(math.NaN())))
}
