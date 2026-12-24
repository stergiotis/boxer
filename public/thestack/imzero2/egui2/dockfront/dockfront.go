// Package dockfront keeps the tab in front of a dock and an app's own value
// for it the same. The dock does not say which tab is in front; a tab's body
// does, by a probe that reports only when the body was drawn, one frame late.
// So an app whose tab is also state (what it reads, what an agent may set)
// marks each body with [Probes.Mark], asks [Probes.Drawn] before it declares
// the tabs, and lets a [Follow] per strip tell a click on a tab from a value
// that was set elsewhere and whose tab has to be brought forward.
package dockfront

import (
	"math/bits"
	"strconv"

	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// Probes are the probes of one dock's tab bodies. Scope is unique per
// window instance and dock, since the probes share one register.
type Probes struct {
	Scope string
}

// Seq keys the probe of one tab's body.
func (inst Probes) Seq(id uint64) uint64 {
	return c.ProbeSeq(inst.Scope, "tab-"+strconv.FormatUint(id, 16))
}

// Mark arms the probe of one tab's body; it is the first thing in it.
func (inst Probes) Mark(id uint64) { c.CaptureUiAvailableRect(inst.Seq(id)) }

// Drawn is which of the n tabs from base on had their body drawn last frame,
// a bit each; n is at most 32.
func (inst Probes) Drawn(base uint64, n int) (drawn uint32) {
	for i := range n {
		if r, ok := c.CurrentApplicationState.StateManager.GetUiRect(inst.Seq(base + uint64(i))); ok && r.MaxX > r.MinX {
			drawn |= 1 << i
		}
	}
	return
}

// Follow is one strip's tab in front against the app's value for it. The
// zero value is ready, and asks for the value's tab first.
type Follow struct {
	started bool
	value   uint8
	// was is the tabs drawn on the frame before, a bit each.
	was     uint32
	raising bool
}

// Raising says the value was set by something other than a click on the
// strip, and its tab has not come to the front yet: the app activates it.
func (inst *Follow) Raising() bool { return inst.raising }

// Step takes the app's value and the tabs drawn last frame. picked is a tab
// the person brought to the front, to be made the value.
func (inst *Follow) Step(value uint8, drawn uint32) (picked uint8, ok bool) {
	fresh := drawn &^ inst.was
	inst.was = drawn
	front := drawn&(1<<value) != 0
	if !inst.started || value != inst.value {
		inst.started, inst.value, inst.raising = true, value, true
	}
	if front {
		inst.raising = false
		return
	}
	if !inst.raising && fresh != 0 {
		return uint8(bits.TrailingZeros32(fresh)), true
	}
	return
}
