// Package hostwake lets code off the render goroutine ask the imzero2 client
// for a pass now (ADR-0363 §M4, proposed).
//
// The render loop builds a frame only once the client has started a pass, so
// under the reactive cadence (ADR-0062) work that lands between passes — an
// agent's command queued, a background result — waits for the client's
// heartbeat or for input. [Wake] asks for a pass at once. The application that
// launched the client installs the waker with [Set]; until then, and on a
// client that cannot be woken, Wake does nothing. A wake carries no data: the
// pass it brings draws what the render goroutine has.
package hostwake

import "sync/atomic"

var waker atomic.Pointer[func()]

// Set installs the function Wake calls; nil removes it.
func Set(f func()) {
	if f == nil {
		waker.Store(nil)
		return
	}
	waker.Store(&f)
}

// Attach installs the function Wake calls and returns a detach closure that
// clears it only if no newer waker has replaced it. Nil removes the current
// waker and returns a no-op detach.
func Attach(f func()) (detach func()) {
	if f == nil {
		waker.Store(nil)
		return func() {}
	}
	p := &f
	waker.Store(p)
	return func() { waker.CompareAndSwap(p, nil) }
}

// Wake asks the client for a pass. It never blocks, and wakes that arrive
// before the pass they bring are served by that one pass.
func Wake() {
	if f := waker.Load(); f != nil {
		(*f)()
	}
}
