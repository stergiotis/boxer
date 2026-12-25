//go:build wasm

package runtime

// goroutineToken returns 0 on wasm so BindToCurrentGoroutine stays a no-op
// instead of paying runtime.Stack per message on single-threaded wasm targets.
func goroutineToken() uintptr {
	return 0
}
