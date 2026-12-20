package carrierclient

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// fakeCarrier answers every tree request on server with snap until the pipe
// closes. It is lenient where the codec tests are strict: it runs past the end
// of the test, when a failed read only means the client hung up.
func fakeCarrier(t *testing.T, server net.Conn, snap *TreeSnapshot) {
	t.Helper()
	fakeCarrierSeq(t, server, func(int) *TreeSnapshot { return snap })
}

// fakeCarrierSeq answers the n-th tree request (from 1) with snaps(n), for a
// scene that changes between reads.
func fakeCarrierSeq(t *testing.T, server net.Conn, snaps func(n int) *TreeSnapshot) {
	t.Helper()
	fakeCarrierRec(t, server, snaps, nil)
}

// sentInput is an input event the fake carrier received, with the number of
// trees it had served by then.
type sentInput struct {
	ev    *InputEvent
	trees int
}

// inputLog collects what a fake carrier received.
type inputLog struct {
	mu   sync.Mutex
	sent []sentInput
}

func (inst *inputLog) add(s sentInput) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.sent = append(inst.sent, s)
}

func (inst *inputLog) all() []sentInput {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return slices.Clone(inst.sent)
}

// fakeCarrierRec is fakeCarrierSeq recording every input event into in,
// when not nil.
func fakeCarrierRec(t *testing.T, server net.Conn, snaps func(n int) *TreeSnapshot, in *inputLog) {
	t.Helper()
	go func() {
		served := 0
		br := bufio.NewReader(server)
		for {
			payload, e := readMaskedFrame(br)
			if e != nil {
				return
			}
			if len(payload) > 0 && payload[0] == prefixInput && in != nil {
				ev := &InputEvent{}
				if proto.Unmarshal(payload[1:], ev) == nil {
					in.add(sentInput{ev: ev, trees: served})
				}
				continue
			}
			if len(payload) == 0 || payload[0] != prefixSession {
				continue
			}
			ctl := &SessionControl{}
			if proto.Unmarshal(payload[1:], ctl) != nil {
				return
			}
			if _, ok := ctl.GetControl().(*SessionControl_TreeRequest); !ok {
				continue
			}
			served++
			reply, e := proto.Marshal(&SessionControl{
				Control: &SessionControl_TreeSnapshot{TreeSnapshot: snaps(served)},
			})
			if e != nil {
				return
			}
			reply = append([]byte{prefixSession}, reply...)
			head := []byte{0x80 | opBinary}
			if n := len(reply); n <= 125 {
				head = append(head, byte(n))
			} else {
				head = append(head, 126)
				head = binary.BigEndian.AppendUint16(head, uint16(n))
			}
			if _, e = server.Write(append(head, reply...)); e != nil {
				return
			}
		}
	}()
}

func readMaskedFrame(r *bufio.Reader) (payload []byte, err error) {
	var b [2]byte
	if _, err = io.ReadFull(r, b[:]); err != nil {
		return nil, err
	}
	length := uint64(b[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err = io.ReadFull(r, ext[:]); err != nil {
			return nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err = io.ReadFull(r, ext[:]); err != nil {
			return nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	var mask [4]byte
	if _, err = io.ReadFull(r, mask[:]); err != nil {
		return nil, err
	}
	payload = make([]byte, length)
	if _, err = io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	for i := range payload {
		payload[i] ^= mask[i&3]
	}
	return payload, nil
}

func TestRunTraceSettlesAfterWaitAndRead(t *testing.T) {
	// settleMs applies to any step: a wait or read that succeeds at once still
	// pauses for what the frame is doing before the next step runs.
	ws, server := pipeConn(t)
	fakeCarrier(t, server, &TreeSnapshot{Nodes: []*TreeNode{
		{Id: 1, Role: "button", Name: "Run"},
		{Id: 2, Role: "label", Value: "rows 42"},
	}})
	c := &Client{ws: ws, log: zerolog.Nop()}
	for _, st := range []Step{
		{Do: "wait", Name: "Run", SettleMs: 300},
		{Do: "read", Role: "label", ValueContains: "rows", Pattern: `rows (?P<n>\d+)`, SettleMs: 300},
	} {
		start := time.Now()
		require.NoError(t, RunTrace(c, []Step{st}, RunOptions{Timeout: 2 * time.Second, Logger: zerolog.Nop()}))
		assert.GreaterOrEqual(t, time.Since(start), 300*time.Millisecond, st.Do)
	}
}

// A step's own timeoutMs replaces the run's for that step only.
func TestRunTraceStepTimeoutOverridesTheRuns(t *testing.T) {
	never := []Step{{Do: "wait", Name: "Never", TimeoutMs: 300}, {Do: "wait", Name: "Never"}}
	for i, st := range never {
		ws, server := pipeConn(t)
		fakeCarrier(t, server, &TreeSnapshot{Nodes: []*TreeNode{{Id: 1, Role: "Window", Name: "w"}}})
		start := time.Now()
		err := RunTrace(&Client{ws: ws, log: zerolog.Nop()}, []Step{st}, RunOptions{Timeout: time.Second, Logger: zerolog.Nop()})
		require.Error(t, err)
		if i == 0 {
			assert.Less(t, time.Since(start), 900*time.Millisecond)
		} else {
			assert.GreaterOrEqual(t, time.Since(start), time.Second)
		}
	}
	_, err := ParseTrace(strings.NewReader(`{"do":"wait","name":"x","timeoutMs":-1}`))
	require.Error(t, err)
}

func TestRunTraceDryRunSkipsWait(t *testing.T) {
	// A dry run sends no input, so a wait on what that input would have
	// produced must not poll until the timeout and fail the run.
	ws, server := pipeConn(t)
	fakeCarrier(t, server, &TreeSnapshot{Nodes: []*TreeNode{{Id: 1, Role: "button", Name: "Run"}}})
	c := &Client{ws: ws, log: zerolog.Nop()}
	start := time.Now()
	err := RunTrace(c, []Step{{Do: "wait", Name: "Result"}}, RunOptions{
		DryRun: true, Timeout: time.Second, Logger: zerolog.Nop(),
	})
	require.NoError(t, err)
	assert.Less(t, time.Since(start), 500*time.Millisecond)
}

func TestRunTraceTypeFailsWhenFocusDoesNotMove(t *testing.T) {
	// The host never reports the composer focused: the text would go to
	// whatever holds focus, so the step fails instead of typing blind.
	ws, server := pipeConn(t)
	fakeCarrier(t, server, &TreeSnapshot{Nodes: []*TreeNode{{Id: 7, Role: "multiline_text_input"}}})
	c := &Client{ws: ws, log: zerolog.Nop()}
	err := RunTrace(c, []Step{{Do: "type", ID: 7, Text: "hello"}}, RunOptions{Timeout: 500 * time.Millisecond, Logger: zerolog.Nop()})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "focus did not move")
}

func TestRunTraceTypeWaitsForFocusThenForTheText(t *testing.T) {
	ws, server := pipeConn(t)
	fakeCarrierSeq(t, server, func(n int) *TreeSnapshot {
		node := &TreeNode{Id: 7, Role: "multiline_text_input"}
		if n >= 2 {
			node.Flags = FlagFocused
		}
		if n >= 3 {
			node.Value = "hello"
		}
		return &TreeSnapshot{Nodes: []*TreeNode{node}}
	})
	c := &Client{ws: ws, log: zerolog.Nop()}
	require.NoError(t, RunTrace(c, []Step{{Do: "type", ID: 7, Text: "hello"}}, RunOptions{Timeout: 2 * time.Second, Logger: zerolog.Nop()}))
}

func TestRunTraceTypeOverTheSameTextLands(t *testing.T) {
	ws, server := pipeConn(t)
	fakeCarrier(t, server, &TreeSnapshot{Nodes: []*TreeNode{{Id: 7, Role: "text_input", Flags: FlagFocused, Value: "hello"}}})
	c := &Client{ws: ws, log: zerolog.Nop()}
	require.NoError(t, RunTrace(c, []Step{{Do: "type", ID: 7, Text: "hello"}}, RunOptions{Timeout: 500 * time.Millisecond, Logger: zerolog.Nop()}))
}

func TestRunTraceTypeFailsWhenTheTextDoesNotLand(t *testing.T) {
	ws, server := pipeConn(t)
	fakeCarrier(t, server, &TreeSnapshot{Nodes: []*TreeNode{{Id: 7, Role: "text_input", Flags: FlagFocused}}})
	c := &Client{ws: ws, log: zerolog.Nop()}
	err := RunTrace(c, []Step{{Do: "type", ID: 7, Text: "hello"}}, RunOptions{Timeout: 500 * time.Millisecond, Logger: zerolog.Nop()})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "did not reach the node")
}

// actions are the AccessKit actions in sent.
func actions(sent []sentInput) (out []*AccessKitAction) {
	for _, s := range sent {
		if a := s.ev.GetAccesskitAction(); a != nil {
			out = append(out, a)
		}
	}
	return
}

// A plain click or a focus on a disabled node fails at the step, sending
// nothing; a pointer click presses the node's centre anyway.
func TestRunTraceRefusesADisabledNode(t *testing.T) {
	snap := &TreeSnapshot{Nodes: []*TreeNode{{Id: 3, Role: "button", Name: "Run", Flags: FlagDisabled, X: 10, Y: 20, W: 40, H: 10}}}
	for _, st := range []Step{{Do: "click", Name: "Run"}, {Do: "focus", Name: "Run"}, {Do: "type", Name: "Run", Text: "x"}} {
		ws, server := pipeConn(t)
		in := &inputLog{}
		fakeCarrierRec(t, server, func(int) *TreeSnapshot { return snap }, in)
		c := &Client{ws: ws, log: zerolog.Nop()}
		start := time.Now()
		err := RunTrace(c, []Step{st}, RunOptions{Timeout: 2 * time.Second, Logger: zerolog.Nop()})
		require.Error(t, err, st.Do)
		assert.Contains(t, err.Error(), "node is present but disabled", st.Do)
		assert.Less(t, time.Since(start), time.Second, "%s fails at once", st.Do)
		assert.Empty(t, in.all(), st.Do)
	}

	ws, server := pipeConn(t)
	in := &inputLog{}
	fakeCarrierRec(t, server, func(int) *TreeSnapshot { return snap }, in)
	c := &Client{ws: ws, log: zerolog.Nop()}
	require.NoError(t, RunTrace(c, []Step{{Do: "click", Name: "Run", Pointer: true, SettleMs: 1}}, RunOptions{Timeout: 2 * time.Second, Logger: zerolog.Nop()}))
	var presses int
	for _, s := range in.all() {
		if b := s.ev.GetMouseButton(); b != nil {
			presses++
			assert.Equal(t, float32(30), b.GetX())
			assert.Equal(t, float32(25), b.GetY())
		}
	}
	assert.Equal(t, 2, presses, "a press and a release at the centre")
}

// A click with whenEnabled waits until the node is enabled and clicks it
// once, from the tree that showed it so; one that stays disabled fails at
// the timeout with the disabled message.
func TestRunTraceClickWhenEnabled(t *testing.T) {
	disabled := &TreeSnapshot{Nodes: []*TreeNode{{Id: 3, Role: "button", Name: "Run", Flags: FlagDisabled}}}
	enabled := &TreeSnapshot{Nodes: []*TreeNode{{Id: 3, Role: "button", Name: "Run"}}}
	ws, server := pipeConn(t)
	in := &inputLog{}
	fakeCarrierRec(t, server, func(n int) *TreeSnapshot {
		if n < 4 {
			return disabled
		}
		return enabled
	}, in)
	c := &Client{ws: ws, log: zerolog.Nop()}
	require.NoError(t, RunTrace(c, []Step{{Do: "click", Name: "Run", WhenEnabled: true, SettleMs: 1}}, RunOptions{Timeout: 5 * time.Second, Logger: zerolog.Nop()}))
	sent := in.all()
	acts := actions(sent)
	require.Len(t, acts, 1)
	assert.Equal(t, uint64(3), acts[0].GetNodeId())
	assert.Equal(t, uint32(ActionClick), acts[0].GetAction())
	assert.Equal(t, 4, sent[0].trees, "sent after the tree that showed it enabled: the step's own, then three polls")

	ws, server = pipeConn(t)
	in = &inputLog{}
	fakeCarrierRec(t, server, func(int) *TreeSnapshot { return disabled }, in)
	c = &Client{ws: ws, log: zerolog.Nop()}
	err := RunTrace(c, []Step{{Do: "click", Name: "Run", WhenEnabled: true}}, RunOptions{Timeout: 500 * time.Millisecond, Logger: zerolog.Nop()})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "still not ready before the timeout")
	assert.Contains(t, err.Error(), "node is present but disabled")
	assert.Empty(t, actions(in.all()))
}

// A dry run resolves the anchor and sends nothing, disabled or not: a node
// disabled at launch says nothing about it when its step would run.
func TestRunTraceDryRunDoesNotRefuseADisabledNode(t *testing.T) {
	ws, server := pipeConn(t)
	in := &inputLog{}
	fakeCarrierRec(t, server, func(int) *TreeSnapshot {
		return &TreeSnapshot{Nodes: []*TreeNode{{Id: 3, Role: "button", Name: "Run", Flags: FlagDisabled}}}
	}, in)
	c := &Client{ws: ws, log: zerolog.Nop()}
	require.NoError(t, RunTrace(c, []Step{{Do: "click", Name: "Run"}}, RunOptions{DryRun: true, Timeout: time.Second, Logger: zerolog.Nop()}))
	assert.Empty(t, in.all())
}

func TestRunTraceClickWhenEnabledInitiallyAbsent(t *testing.T) {
	empty := &TreeSnapshot{}
	enabled := &TreeSnapshot{Nodes: []*TreeNode{{Id: 9, Role: "button", Name: "Submit"}}}
	ws, server := pipeConn(t)
	in := &inputLog{}
	fakeCarrierRec(t, server, func(n int) *TreeSnapshot {
		if n < 3 {
			return empty
		}
		return enabled
	}, in)
	c := &Client{ws: ws, log: zerolog.Nop()}
	require.NoError(t, RunTrace(c, []Step{{Do: "click", Name: "Submit", WhenEnabled: true, SettleMs: 1}}, RunOptions{Timeout: 5 * time.Second, Logger: zerolog.Nop()}))
	acts := actions(in.all())
	require.Len(t, acts, 1)
	assert.Equal(t, uint64(9), acts[0].GetNodeId())
}

func TestPassiveClientFailsFast(t *testing.T) {
	ws, _ := pipeConn(t)
	c := &Client{
		ws:     ws,
		log:    zerolog.Nop(),
		roster: &Roster{YouRole: Role_ROLE_PASSIVE},
	}
	assert.Equal(t, Role_ROLE_PASSIVE, c.Role())
	_, err := c.Tree(time.Second)
	assert.ErrorIs(t, err, ErrPassiveSession)
	_, err = c.Capture("shot", false, false, time.Second)
	assert.ErrorIs(t, err, ErrPassiveSession)
	err = c.ClickNode(1)
	assert.ErrorIs(t, err, ErrPassiveSession)
}
