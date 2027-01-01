package carrierwatch

import (
	"bufio"
	"encoding/binary"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/videodecode"
)

// receive passes on what the client sends, until it leaves.
func (inst peer) receive(got chan<- outgoing) {
	r := bufio.NewReader(inst.conn)
	for {
		var head [2]byte
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return
		}
		n := uint64(head[1] & 0x7f)
		switch n {
		case 126:
			var b [2]byte
			_, _ = io.ReadFull(r, b[:])
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			_, _ = io.ReadFull(r, b[:])
			n = binary.BigEndian.Uint64(b[:])
		}
		var mask [4]byte
		_, _ = io.ReadFull(r, mask[:])
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		for i := range body {
			body[i] ^= mask[i&3]
		}
		if head[0]&0xf != 2 {
			continue
		}
		var m outgoing
		switch body[0] {
		case 2:
			m.input = &carrierclient.InputEvent{}
			assert.NoError(inst.t, proto.Unmarshal(body[1:], m.input))
		case 3:
			m.control = &carrierclient.SessionControl{}
			assert.NoError(inst.t, proto.Unmarshal(body[1:], m.control))
			if m.control.GetClientHello() != nil {
				continue
			}
			if caps := m.control.GetDecodeCapabilities(); caps != nil {
				if inst.caps != nil {
					inst.caps <- caps
				}
				continue
			}
		}
		got <- m
	}
}

func (inst peer) roster(role carrierclient.Role, count uint32) {
	inst.send(3, &carrierclient.SessionControl{Control: &carrierclient.SessionControl_Roster{Roster: &carrierclient.Roster{YouRole: role, Count: count}}})
}

func (inst peer) clipboard(text string) {
	inst.send(3, &carrierclient.SessionControl{Control: &carrierclient.SessionControl_Clipboard{Clipboard: &carrierclient.ClipboardData{Text: text}}})
}

func typed(s string) *carrierclient.InputEvent {
	return &carrierclient.InputEvent{Event: &carrierclient.InputEvent_Text{Text: &carrierclient.TextInput{Text: s}}}
}

func moved(x float32) *carrierclient.InputEvent {
	return &carrierclient.InputEvent{Event: &carrierclient.InputEvent_MouseMove{MouseMove: &carrierclient.MouseMove{X: x}}}
}

func next(t *testing.T, got <-chan outgoing) (m outgoing) {
	t.Helper()
	select {
	case m = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("the host got nothing")
	}
	return m
}

// controlled starts a watcher on a host that sends no picture and whose roster
// the test writes; peers has the connections and got what they receive.
func controlled(t *testing.T, cfg Config) (w *Watcher, peers <-chan peer, got <-chan outgoing) {
	t.Helper()
	ps, msgs := make(chan peer, 4), make(chan outgoing, 64)
	address, _ := fakeHost(t, func(_ int, p peer) {
		p.hello("mesh", 64, 64)
		ps <- p
		p.receive(msgs)
	})
	cfg.Open = dial(address)
	return start(t, cfg), ps, msgs
}

func TestWatchingSendsNothing(t *testing.T) {
	t.Parallel()
	copied := make(chan string, 1)
	w, peers, got := controlled(t, Config{OnClipboard: func(s string) { copied <- s }})
	p := <-peers
	p.roster(carrierclient.Role_ROLE_ACTIVE, 1)
	eventually(t, "the active role", func() bool { return w.Status().Active })
	assert.False(t, w.Status().InControl)
	assert.False(t, w.Send(typed("a")))
	assert.False(t, w.Paste("b"))
	assert.False(t, w.Resize(10, 20, 1))
	assert.False(t, w.SetLane(true))
	p.clipboard("not asked for")
	p.roster(carrierclient.Role_ROLE_ACTIVE, 2) // read after the copy
	eventually(t, "the second viewer", func() bool { return w.Status().Viewers == 2 })

	// The first message is the one after control, and so is the first copy.
	w.SetControl(true)
	require.True(t, w.Status().InControl, "the host has said so already")
	require.True(t, w.Send(typed("c")))
	assert.Equal(t, "c", next(t, got).input.GetText().GetText())
	require.True(t, w.Resize(640, 480, 1.5))
	size := next(t, got).control.GetViewportResize()
	assert.Equal(t, []float32{640, 480, 1.5}, []float32{size.GetLogicalWidth(), size.GetLogicalHeight(), size.GetPixelScale()})
	for _, meshes := range []bool{true, false} {
		require.True(t, w.SetLane(meshes))
		lane := next(t, got).control.GetSetLane()
		require.NotNil(t, lane)
		assert.Equal(t, meshes, lane.GetMeshes())
	}
	p.clipboard("asked for")
	assert.Equal(t, "asked for", <-copied)
}

func TestInputArrivesInOrderWithMovementsJoined(t *testing.T) {
	t.Parallel()
	w, peers, got := controlled(t, Config{})
	(<-peers).roster(carrierclient.Role_ROLE_ACTIVE, 1)
	eventually(t, "the active role", func() bool { return w.Status().Active })
	w.SetControl(true)
	w.Send(moved(1), moved(2), typed("a"), moved(3), moved(4))
	w.Paste("p")
	w.Send(typed("b"))
	assert.Equal(t, float32(2), next(t, got).input.GetMouseMove().GetX())
	assert.Equal(t, "a", next(t, got).input.GetText().GetText())
	assert.Equal(t, float32(4), next(t, got).input.GetMouseMove().GetX())
	assert.Equal(t, "p", next(t, got).control.GetClipboard().GetText())
	assert.Equal(t, "b", next(t, got).input.GetText().GetText())

	w.SetControl(false)
	end := next(t, got).input.GetFocus()
	require.NotNil(t, end, "what is held is released")
	assert.False(t, end.GetFocused())
	assert.False(t, w.Send(typed("late")))
	assert.False(t, w.Status().Control)
}

func TestControlIsTakenAndLostToAnother(t *testing.T) {
	t.Parallel()
	w, peers, got := controlled(t, Config{})
	p := <-peers
	p.roster(carrierclient.Role_ROLE_PASSIVE, 2)
	eventually(t, "the passive role", func() bool { return w.Status().Viewers == 2 })
	w.SetControl(true)
	assert.NotNil(t, next(t, got).control.GetTakeSession())
	assert.False(t, w.Status().InControl, "asked for, not given")
	assert.False(t, w.Send(typed("early")))
	p.roster(carrierclient.Role_ROLE_PASSIVE, 3) // a third viewer, not a refusal
	eventually(t, "the third viewer", func() bool { return w.Status().Viewers == 3 })
	assert.True(t, w.Status().Control)
	p.roster(carrierclient.Role_ROLE_ACTIVE, 3)
	eventually(t, "control", func() bool { return w.Status().InControl })

	p.roster(carrierclient.Role_ROLE_PASSIVE, 3)
	eventually(t, "the takeover", func() bool { return !w.Status().TakenAt.IsZero() })
	st := w.Status()
	assert.False(t, st.Control, "it does not take it back")
	assert.False(t, st.InControl)
	p.roster(carrierclient.Role_ROLE_ACTIVE, 1)
	eventually(t, "the active role again", func() bool { return w.Status().Active })
	assert.False(t, w.Status().InControl, "nor when it falls back to it")
	w.SetControl(true)
	assert.True(t, w.Status().TakenAt.IsZero())
}

func TestANewConnectionHasNoControl(t *testing.T) {
	t.Parallel()
	w, peers, got := controlled(t, Config{})
	assert.False(t, w.Send(typed("a")))
	p := <-peers
	p.roster(carrierclient.Role_ROLE_ACTIVE, 1)
	eventually(t, "the active role", func() bool { return w.Status().Active })
	w.SetControl(true)
	_ = p.conn.Close()
	(<-peers).roster(carrierclient.Role_ROLE_ACTIVE, 1)
	eventually(t, "the second connection", func() bool { st := w.Status(); return st.Connects == 2 && st.Active })
	assert.False(t, w.Status().Control)
	assert.False(t, w.Send(typed("b")))
	assert.Empty(t, got)
}

// That a loss ended control is remembered over the connections that follow,
// until the person settles it.
func TestControlLostWithTheConnection(t *testing.T) {
	t.Parallel()
	w, peers, _ := controlled(t, Config{})
	p := <-peers
	p.roster(carrierclient.Role_ROLE_ACTIVE, 1)
	eventually(t, "the active role", func() bool { return w.Status().Active })
	lose := func() {
		t.Helper()
		before := w.Status().Connects
		_ = p.conn.Close()
		p = <-peers
		p.roster(carrierclient.Role_ROLE_ACTIVE, 1)
		eventually(t, "the next connection", func() bool { st := w.Status(); return st.Connects == before+1 && st.Active })
	}
	w.SetControl(true)
	w.SetControl(false)
	lose()
	assert.False(t, w.Status().ControlLost, "it was given up before")
	w.SetControl(true)
	lose()
	assert.True(t, w.Status().ControlLost)
	lose()
	assert.True(t, w.Status().ControlLost, "still")
	w.SetControl(true)
	assert.False(t, w.Status().ControlLost)

	w.update(func(st *Status) { st.Control, st.ControlLost = false, true })
	w.LeaveControl()
	assert.False(t, w.Status().ControlLost)
	assert.False(t, w.Status().Control)
}

// The host hears of every picture, counted from the keyframe this viewer
// joined at, and anew for each stream.
func TestTheHostHearsOfEveryPicture(t *testing.T) {
	t.Parallel()
	needsFfmpeg(t, videodecode.CodecVP9)
	units, pw, ph, err := videodecode.TestStream(videodecode.CodecVP9)
	require.NoError(t, err)
	peers, got := make(chan peer, 1), make(chan outgoing, 64)
	address, _ := fakeHost(t, func(_ int, p peer) {
		peers <- p
		p.receive(got)
	})
	w := start(t, Config{Open: dial(address)})
	p := <-peers
	for _, first := range []uint64{7, 0} {
		p.hello("vp09.00.10.08", pw, ph)
		for i, au := range units {
			p.video(first+uint64(i), i == 0, au)
			shown := next(t, got).control.GetFrameShown() // one at a time, so none is joined to the next
			require.NotNil(t, shown)
			assert.Equal(t, first+uint64(i), shown.GetFrameIndex())
		}
	}
	assert.False(t, w.Status().Control, "it says so without control")
}

func TestReportsThatWaitAreJoined(t *testing.T) {
	t.Parallel()
	out := &outbox{wake: make(chan struct{}, 1)}
	for i := range uint64(2 * maxQueued) {
		out.report(i)
	}
	msgs, err := out.take()
	require.NoError(t, err)
	require.Len(t, msgs, 1)
	assert.Equal(t, uint64(2*maxQueued-1), msgs[0].control.GetFrameShown().GetFrameIndex())
	msgs, _ = out.take()
	assert.Empty(t, msgs)
}

func TestAHostThatDoesNotReadEndsTheConnection(t *testing.T) {
	t.Parallel()
	out := &outbox{wake: make(chan struct{}, 1)}
	for range maxQueued {
		out.put(outgoing{input: typed("a")})
	}
	_, err := out.take()
	require.NoError(t, err)
	for range maxQueued + 1 {
		out.put(outgoing{input: typed("a")})
	}
	for range maxQueued {
		out.put(outgoing{input: moved(1)}) // costs one place
	}
	msgs, err := out.take()
	assert.ErrorIs(t, err, ErrBehind)
	assert.Len(t, msgs, maxQueued+2)

	w, peers, _ := controlled(t, Config{})
	(<-peers).roster(carrierclient.Role_ROLE_ACTIVE, 1)
	eventually(t, "the active role", func() bool { return w.Status().Active })
	w.SetControl(true)
	w.mu.Lock()
	w.out.fail(ErrBehind)
	w.mu.Unlock()
	w.Send(typed("a"))
	eventually(t, "the end", func() bool { st := w.Status(); return st.State == StateLost && assert.ErrorIs(t, st.Err, ErrBehind) })
}
