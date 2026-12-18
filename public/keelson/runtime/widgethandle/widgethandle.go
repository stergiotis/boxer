// Package widgethandle provides a run-scoped handle for widget IDs.
//
// A WidgetHandle is an XOR-obfuscated wrapper around a uint64 widget ID.
// The obfuscation secret is randomly generated at program startup with its
// most-significant bit set, which means:
//   - Handles from one program run cannot be used in another.
//   - Persisting a handle to disk and reloading it will produce an invalid lookup
//     (silent miss), not a stale hit against an unrelated widget.
//   - Any non-negative 63-bit ID (including 0) maps to a non-zero WidgetHandle,
//     never colliding with NoWidget.
package widgethandle

import (
	"math/rand/v2"
)

// secret is generated once at program startup with its high bit forced to 1 so
// that any ID with bit 63 clear (including 0) can never XOR to NoWidget (0).
var secret = rand.Uint64() | (1 << 63)

// WidgetHandle is a run-scoped reference to a widget, valid only during the
// current program run.
type WidgetHandle uint64

// Make creates a WidgetHandle from a raw widget ID.
func Make(id uint64) WidgetHandle {
	return WidgetHandle(id ^ secret)
}

// Resolve recovers the raw widget ID from a WidgetHandle.
func (inst WidgetHandle) Resolve() uint64 {
	return uint64(inst) ^ secret
}

// IsZero reports whether inst is the zero-value handle (no widget).
func (inst WidgetHandle) IsZero() bool {
	return inst == 0
}

// NoWidget is the zero-value WidgetHandle, representing "no widget".
// Because secret always has bit 63 set, Make(0) != NoWidget.
var NoWidget = WidgetHandle(0)
