package carrierwatch

import (
	"errors"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
)

const (
	// maxQueued bounds what waits for a connection that does not take it.
	maxQueued = 4096
	// MaxPaste is the most text [Watcher.Paste] takes. Nothing else gets
	// through while it is sent, and the host leaves a viewer that does not
	// answer a ping within five seconds.
	MaxPaste = 1 << 20
)

// ErrBehind ends a connection that does not take the input as fast as it is
// made. Leaving some of it out would be worse: the host would act on the rest.
var ErrBehind = errors.New("the host does not take the input")

// outgoing is one message to the host; one field is set.
type outgoing struct {
	input   *carrierclient.InputEvent
	control *carrierclient.SessionControl
}

func (inst outgoing) isMove() (yes bool) { return inst.input.GetMouseMove() != nil }

// outbox is the queue between whoever makes input and the goroutine that
// writes it to one connection.
type outbox struct {
	mu    sync.Mutex
	items []outgoing
	// shown is the newest picture the host was not told of yet.
	shown    uint64
	hasShown bool
	err      error
	// wake has room for one, so that a signal is never lost nor waited for.
	wake chan struct{}
}

// put appends the messages. A movement right after another replaces it.
func (inst *outbox) put(msgs ...outgoing) {
	inst.mu.Lock()
	for _, m := range msgs {
		if n := len(inst.items); n > 0 && m.isMove() && inst.items[n-1].isMove() {
			inst.items[n-1] = m
			continue
		}
		inst.items = append(inst.items, m)
	}
	if len(inst.items) > maxQueued && inst.err == nil {
		inst.err = eb.Build().Int("waiting", len(inst.items)).Errorf("unable to go on: %w", ErrBehind)
	}
	inst.mu.Unlock()
	inst.signal()
}

func (inst *outbox) signal() {
	select {
	case inst.wake <- struct{}{}:
	default:
	}
}

// report tells the host that the picture of frame index is there. Of several
// that wait only the last is sent, so a connection that takes none does not
// fill the queue with them.
func (inst *outbox) report(index uint64) {
	inst.mu.Lock()
	inst.shown, inst.hasShown = index, true
	inst.mu.Unlock()
	inst.signal()
}

func (inst *outbox) take() (msgs []outgoing, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	msgs, inst.items = inst.items, nil
	if inst.hasShown {
		inst.hasShown = false
		msgs = append(msgs, outgoing{control: &carrierclient.SessionControl{
			Control: &carrierclient.SessionControl_FrameShown{FrameShown: &carrierclient.FrameShown{FrameIndex: inst.shown}},
		}})
	}
	return msgs, inst.err
}

func (inst *outbox) fail(err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.err == nil {
		inst.err = err
	}
}

// startSending opens the queue of a connection and the goroutine that empties
// it. The function it returns ends both and says why the connection ended,
// which is the sending side's reason if it has one.
func (inst *Watcher) startSending(client *carrierclient.Client) (end func(err error) error) {
	out := &outbox{wake: make(chan struct{}, 1)}
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-quit:
				return
			case <-out.wake:
			}
			msgs, err := out.take()
			for _, m := range msgs {
				if err != nil {
					break
				}
				if m.control != nil {
					err = client.PostControl(m.control)
				} else {
					err = client.PostInput(m.input)
				}
			}
			if err != nil {
				out.fail(err)
				_ = client.Close() // ends the reading side too
				return
			}
		}
	}()
	inst.mu.Lock()
	inst.out = out
	inst.mu.Unlock()
	return func(err error) error {
		inst.mu.Lock()
		inst.out = nil
		inst.mu.Unlock()
		close(quit)
		<-done
		if _, sErr := out.take(); sErr != nil {
			return sErr
		}
		return err
	}
}

// setRole takes over what the roster says. inst.mu is held.
func (inst *Watcher) setRole(active bool) {
	st := &inst.status
	if st.InControl && !active {
		// The host has already released what this viewer held.
		st.Control, st.TakenAt = false, time.Now()
	}
	st.Active = active
	st.InControl = st.Control && active
	if !active {
		st.Cursor = 0
	}
}

// SetControl asks for the session, taking it from another viewer if need be,
// or gives up control. It does nothing without a connection. Status.InControl
// says when it is there.
func (inst *Watcher) SetControl(on bool) {
	inst.mu.Lock()
	st := &inst.status
	if inst.out == nil || on == st.Control {
		inst.mu.Unlock()
		return
	}
	switch {
	case !on && st.InControl:
		// The host releases the keys and buttons still held on this message.
		inst.out.put(outgoing{input: &carrierclient.InputEvent{Event: &carrierclient.InputEvent_Focus{Focus: &carrierclient.Focus{Focused: false}}}})
	case on && !st.Active:
		inst.out.put(outgoing{control: &carrierclient.SessionControl{Control: &carrierclient.SessionControl_TakeSession{TakeSession: &carrierclient.TakeSession{}}}})
	}
	st.Control, st.InControl = on, on && st.Active
	if on {
		st.TakenAt, st.ControlLost = time.Time{}, false
	}
	inst.mu.Unlock()
	inst.changed()
}

// LeaveControl says that control which a lost connection ended is not wanted
// back.
func (inst *Watcher) LeaveControl() {
	inst.update(func(st *Status) { st.ControlLost = false })
}

// Send queues input for the host, in order, and does not wait. Without control
// it drops it and returns false. The events belong to the watcher afterwards.
func (inst *Watcher) Send(events ...*carrierclient.InputEvent) (sent bool) {
	msgs := make([]outgoing, len(events))
	for i, ev := range events {
		msgs[i].input = ev
	}
	return inst.queue(msgs...)
}

// Paste queues text the host pastes into whatever has its keyboard, among the
// input sent around it. Text over [MaxPaste] is refused, and so is any without
// control.
func (inst *Watcher) Paste(text string) (sent bool) {
	if len(text) > MaxPaste {
		return false
	}
	return inst.queue(outgoing{control: &carrierclient.SessionControl{
		Control: &carrierclient.SessionControl_Clipboard{Clipboard: &carrierclient.ClipboardData{Text: text}},
	}})
}

// Resize asks the host to lay its screen out in width by height points at scale
// pixels per point, for every viewer. Without control it does nothing and
// returns false. The host bounds what it is asked for, and answers a change
// with a new stream, whose size the status then has.
func (inst *Watcher) Resize(width, height, scale float32) (sent bool) {
	return inst.queue(outgoing{control: &carrierclient.SessionControl{
		Control: &carrierclient.SessionControl_ViewportResize{ViewportResize: &carrierclient.ViewportResize{
			LogicalWidth: width, LogicalHeight: height, PixelScale: scale,
		}},
	}})
}

func (inst *Watcher) queue(msgs ...outgoing) (sent bool) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if inst.out == nil || !inst.status.InControl {
		return false
	}
	inst.out.put(msgs...)
	return true
}
