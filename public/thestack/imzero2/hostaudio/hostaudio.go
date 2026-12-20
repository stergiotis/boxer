// Package hostaudio joins the two ends of the audio lane inside the Go host
// (ADR-0372 §SD4): the device that plays an app's sound through a
// remote viewer, and the application that launched the imzero2 client and
// holds the pipes to its carrier.
//
// Neither end knows the other, and either may come first. The application
// attaches its lane ([Attach]), says when the client has opened its end
// ([Lane.Connected]) and hands in what arrives ([Deliver]); the device sends
// ([Send]) and says where arrivals go ([SetReceiver]). Until both are there
// a message goes nowhere, which the device reads as nobody listening.
//
// Whether a lane exists is also what a host chooses its device by ([Await]):
// a client that never opens its end has no carrier, and its person is at the
// machine, not at a viewer's page.
package hostaudio

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/stergiotis/boxer/public/thestack/imzero2/lanesink"
)

// Lane is one application's audio lane as this package holds it.
type Lane struct {
	send       func(msg []byte)
	started    time.Time
	connected  chan struct{}
	detached   chan struct{}
	once       sync.Once
	detachOnce sync.Once
}

var (
	lane     atomic.Pointer[Lane]
	receiver atomic.Pointer[func(msg []byte)]

	earlyMu     sync.Mutex
	earlyDevice []byte
)

// Attach makes send the way a lane message leaves toward the client's
// carrier, replacing an earlier lane. The function must not wait and must
// not keep msg. Passing nil clears the lane and returns a detached handle.
// The lane is not connected yet: the client has not opened its end.
func Attach(send func(msg []byte)) (l *Lane) {
	if send == nil {
		prev := lane.Swap(nil)
		earlyMu.Lock()
		earlyDevice = nil
		earlyMu.Unlock()
		if prev != nil {
			prev.detachOnce.Do(func() { close(prev.detached) })
		}
		l = &Lane{started: time.Now(), connected: make(chan struct{}), detached: make(chan struct{})}
		l.detachOnce.Do(func() { close(l.detached) })
		return l
	}
	l = &Lane{send: send, started: time.Now(), connected: make(chan struct{}), detached: make(chan struct{})}
	prev := lane.Swap(l)
	earlyMu.Lock()
	earlyDevice = nil
	earlyMu.Unlock()
	if prev != nil {
		prev.detachOnce.Do(func() { close(prev.detached) })
	}
	return l
}

// Connected records that the client opened its end of the lane. Idempotent.
func (inst *Lane) Connected() {
	inst.once.Do(func() { close(inst.connected) })
}

// Detach removes the lane, unless a later one has replaced it, and wakes any
// caller waiting in [Await]. Reports whether this call removed the active lane.
func (inst *Lane) Detach() (removed bool) {
	removed = lane.CompareAndSwap(inst, nil)
	if removed {
		earlyMu.Lock()
		earlyDevice = nil
		earlyMu.Unlock()
	}
	inst.detachOnce.Do(func() { close(inst.detached) })
	return removed
}

// Send carries one lane message, without its wire prefix, toward the
// carrier. Without a lane it is dropped.
func Send(msg []byte) {
	if l := lane.Load(); l != nil && l.send != nil {
		l.send(msg)
	}
}

// Await reports whether this process has an audio lane to a carrier. With
// no lane attached it says no at once, and with a connected one yes. For a
// lane the client has not opened yet it waits, until the client does, until
// the lane detaches, or until wait has passed since the lane was attached: a
// client with a carrier opens its end as it starts, so one that has not by
// then has none.
func Await(wait time.Duration) (ok bool) {
	l := lane.Load()
	if l == nil {
		return false
	}
	select {
	case <-l.connected:
		return true
	case <-l.detached:
		return false
	default:
	}
	left := wait - time.Since(l.started)
	if left <= 0 {
		select {
		case <-l.connected:
			return true
		default:
			return false
		}
	}
	timer := time.NewTimer(left)
	defer timer.Stop()
	select {
	case <-l.connected:
		return true
	case <-l.detached:
		return false
	case <-timer.C:
		return false
	}
}

// SetReceiver installs where lane messages from the carrier go and returns
// what removes it again, unless a later receiver has replaced it. Passing nil
// clears the receiver and returns a no-op release. If a device announcement
// arrived before the receiver was installed, it is replayed immediately. The
// function is called off the render path.
func SetReceiver(f func(msg []byte)) (release func()) {
	if f == nil {
		receiver.Store(nil)
		return func() {}
	}
	p := &f
	// The replay comes before the receiver is in force: an announcement that
	// arrives meanwhile is buffered and replayed after it, so f never sees an
	// older device state last.
	for {
		earlyMu.Lock()
		pending := earlyDevice
		earlyDevice = nil
		if pending == nil {
			receiver.Store(p)
			earlyMu.Unlock()
			break
		}
		earlyMu.Unlock()
		f(pending)
	}
	return func() { receiver.CompareAndSwap(p, nil) }
}

// Deliver hands in one lane message that arrived from the carrier. Without a
// receiver, device announcements (KindDevice) while a lane is attached are
// buffered so a receiver installed later observes the current device state;
// other messages are dropped.
func Deliver(msg []byte) {
	if f := receiver.Load(); f != nil {
		(*f)(msg)
		return
	}
	if len(msg) > 0 && lanesink.KindE(msg[0]) == lanesink.KindDevice {
		cp := append([]byte(nil), msg...)
		earlyMu.Lock()
		if f := receiver.Load(); f != nil {
			earlyMu.Unlock()
			(*f)(cp)
			return
		}
		if lane.Load() != nil {
			earlyDevice = cp
		}
		earlyMu.Unlock()
	}
}

// NewLaneDevice returns an audio lane device on this process's lane to its
// client and makes it the receiver. A message the device refuses is passed
// to onRefused, which may be nil. close closes the device and stops it being
// the receiver.
func NewLaneDevice(opts lanesink.Options, onRefused func(err error)) (dev *lanesink.Device, close func()) {
	dev = lanesink.NewDevice(Send, opts)
	release := SetReceiver(func(msg []byte) {
		if err := dev.Receive(msg); err != nil && onRefused != nil {
			onRefused(err)
		}
	})
	return dev, func() {
		release()
		dev.Close()
	}
}
