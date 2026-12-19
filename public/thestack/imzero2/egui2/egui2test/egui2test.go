// Package egui2test is the headless frame harness (ADR-0224's 2026-09-12
// update, ADR-0396 §8): a fffi2 channel with no host behind it, so a
// widget's Render or an app's Frame runs without a client, and the canvas
// and area handles a View derives, so a scripted register lands on the
// widget's own surfaces. It imports no testing package; a test calls
// Install and registers the returned reset as its cleanup. Any module's
// tests may use it.
package egui2test

import (
	"iter"
	"time"

	"github.com/zeebo/xxh3"

	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// discardChannel drops every paint command and never receives anything.
// Its method names are the channel interface's, not this package's.
type discardChannel struct{}

var _ runtime.ChannelI[*runtime.Unmarshaller] = discardChannel{}

func (discardChannel) SyncMultiUseMsg(uint64, []byte) {}
func (discardChannel) SendSingleUseMsg([]byte)        {}
func (discardChannel) FlushMessages()                 {}
func (discardChannel) ReceiveMsg() iter.Seq[*runtime.Unmarshaller] {
	return func(func(*runtime.Unmarshaller) bool) {}
}

func installFffi(ch runtime.ChannelI[*runtime.Unmarshaller]) (fffi *runtime.Fffi2[*runtime.Unmarshaller], reset func()) {
	fffi = runtime.NewFffi2[*runtime.Unmarshaller](ch)
	fffi.BindToCurrentGoroutine()
	typed.SetCurrentFffiVar(fffi)
	sm := c.CurrentApplicationState.StateManager
	sm.ScriptReset()
	c.CurrentApplicationState.GetIdStack().Reset()
	reset = func() {
		sm.ScriptReset()
		c.CurrentApplicationState.GetIdStack().Reset()
	}
	return
}

// Install points the fffi2 runtime at a channel that discards every paint
// command and clears the scripted registers of the current state manager.
// The channel is bound to the calling goroutine, as
// IMZERO2_RENDER_GOROUTINE_CHECK binds a host's: an imzero2 call from any
// other goroutine panics, naming its caller (ADR-0261). The returned func
// clears the scripted registers and resets the widget ID stack.
func Install() (reset func()) {
	_, reset = installFffi(discardChannel{})
	return reset
}

// Eventually polls cond every tick until it holds or wait has passed, and
// says whether it held. cond runs on the calling goroutine, the one Install
// bound the frame to, so it may render: a helper that polls on a goroutine
// of its own (testify's Eventually does) panics at the first imzero2 call.
// cond is asked at least once, and once more after wait has passed.
func Eventually(cond func() bool, wait time.Duration, tick time.Duration) (ok bool) {
	deadline := time.Now().Add(wait)
	for {
		if cond() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(tick)
	}
}

// countingChannel discards like discardChannel but counts the messages, so a
// test can compare what two render paths emit without decoding any of it.
type countingChannel struct{ n *int }

var _ runtime.ChannelI[*runtime.Unmarshaller] = countingChannel{}

func (c countingChannel) SyncMultiUseMsg(uint64, []byte) { *c.n++ }
func (c countingChannel) SendSingleUseMsg([]byte)        { *c.n++ }
func (c countingChannel) FlushMessages()                 {}
func (c countingChannel) ReceiveMsg() iter.Seq[*runtime.Unmarshaller] {
	return func(func(*runtime.Unmarshaller) bool) {}
}

// InstallCounting is Install with a message count: messages returns how many
// have been sent since the last zero, and zero resets it. It is what a test
// uses to assert that one render path emits strictly less than another — a
// hosted render, which stamps no canvas and no sense region, against the
// Render that does (ADR-0228 §SD1).
func InstallCounting() (messages func() int, zero func(), reset func()) {
	n := new(int)
	_, reset = installFffi(countingChannel{n: n})
	return func() int { return *n }, func() { *n = 0 }, reset
}

// Handles derives the canvas and area handles a graphview.View constructed
// with key on ids will use, without consuming the id stack's state, so a
// test can script their registers.
func Handles(ids *c.WidgetIdStack, key string) (canvas, area widgethandle.WidgetHandle) {
	for range c.IdScope(ids.PrepareStr(key)) {
		canvas = widgethandle.Make(ids.PrepareStr("graphview-canvas").Derive())
		area = widgethandle.Make(ids.PrepareStr("graphview-area").Derive())
	}
	return
}

// hashingChannel folds every message's bytes into one running hash, so a
// test can assert that two render paths emit byte-identical paint streams
// without decoding any of it.
type hashingChannel struct{ h *xxh3.Hasher }

var _ runtime.ChannelI[*runtime.Unmarshaller] = hashingChannel{}

func (c hashingChannel) SyncMultiUseMsg(_ uint64, b []byte) { _, _ = c.h.Write(b) }
func (c hashingChannel) SendSingleUseMsg(b []byte)          { _, _ = c.h.Write(b) }
func (c hashingChannel) FlushMessages()                     {}
func (c hashingChannel) ReceiveMsg() iter.Seq[*runtime.Unmarshaller] {
	return func(func(*runtime.Unmarshaller) bool) {}
}

// InstallHashing is Install with a digest of everything sent: sum returns
// the hash of the bytes since the last zero, and zero restarts it. It is
// what a test uses to assert that the row-shaped and the columnar
// declaration paint the same picture to the bit (ADR-0232 §SD2).
func InstallHashing() (sum func() uint64, zero func(), reset func()) {
	h := xxh3.New()
	_, reset = installFffi(hashingChannel{h: h})
	return h.Sum64, h.Reset, reset
}
