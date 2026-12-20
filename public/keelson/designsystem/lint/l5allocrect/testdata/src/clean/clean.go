package clean

import "egui"

var c = egui.C

func topLevel() {
	// AllocateUiAtRect at top level (no enclosing flow) — perfectly fine.
	for range c.AllocateUiAtRect(0, 0, 10, 10).KeepIter() {
	}
}

func insideFrame() {
	// Frame is not a flow container; AllocateUiAtRect inside is fine.
	for range c.Frame().KeepIter() {
		for range c.AllocateUiAtRect(0, 0, 10, 10).KeepIter() {
		}
	}
}

func nonAllocateCall() {
	// Different selector — must not match.
	for range c.Vertical().KeepIter() {
		for range c.Horizontal().KeepIter() {
		}
	}
}

func insideNestedClosure() {
	// A closure resets the flow stack: AllocateUiAtRect inside a deferred callback
	// is not executing inside the enclosing Vertical layout.
	for range c.Vertical().KeepIter() {
		cb := func() {
			for range c.AllocateUiAtRect(0, 0, 10, 10).KeepIter() {
			}
		}
		_ = cb
	}
}
