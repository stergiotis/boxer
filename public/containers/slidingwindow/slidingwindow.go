// Package slidingwindow provides a fixed-capacity, drop-oldest slice buffer
// for retaining a bounded chronological history of recent values.
package slidingwindow

// Window is a fixed-capacity buffer that drops the oldest value on overflow.
// Push is O(1) until full, then O(cap) per push via slice shift so Values
// returns a single contiguous slice in chronological order (oldest first).
//
// Values aliases the backing array; callers needing a stable view across
// mutations must copy. A zero-value Window auto-initializes to capacity 1 on
// the first Push.
//
// Concurrency: Window is not safe for concurrent use.
type Window[T any] struct {
	data []T
	cap  int32
}

// New returns an empty Window holding at most capacity values (clamped to a
// minimum of 1).
func New[T any](capacity int32) (inst *Window[T]) {
	if capacity < 1 {
		capacity = 1
	}
	inst = &Window[T]{
		data: make([]T, 0, capacity),
		cap:  capacity,
	}
	return
}

// Cap returns the maximum number of values the window retains.
func (inst *Window[T]) Cap() (n int32) {
	n = inst.cap
	return
}

// Len returns the number of values currently held (0..Cap).
func (inst *Window[T]) Len() (n int32) {
	n = int32(len(inst.data))
	return
}

// Push appends v, dropping the oldest value once the window is full.
func (inst *Window[T]) Push(v T) {
	if inst.cap < 1 {
		inst.cap = 1
	}
	if int32(len(inst.data)) < inst.cap {
		inst.data = append(inst.data, v)
		return
	}
	copy(inst.data, inst.data[1:])
	inst.data[len(inst.data)-1] = v
}

// Reset drops every held value, keeping the capacity. The window is empty
// afterwards, exactly as a freshly built one is.
//
// The backing array is cleared before truncation so pointer-carrying elements
// are not retained past Reset.
func (inst *Window[T]) Reset() {
	clear(inst.data)
	inst.data = inst.data[:0]
}

// Values returns the held values in chronological order (oldest first). The
// returned slice aliases the backing array.
func (inst *Window[T]) Values() (out []T) {
	out = inst.data
	return
}
