package bindings

import (
	"fmt"
	"runtime/debug"

	"github.com/stergiotis/boxer/public/observability/ph"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
)

// IsolateResult is the outcome of RunIsolated.
type IsolateResult struct {
	// Panicked is true when fn panicked or returned with an unclosed FFFI2
	// deferred-block capture scope; all wire messages, StateManager
	// databindings, seenIds entries, leaked capture frames, and supplied
	// WidgetIdStacks have been rolled back.
	Panicked bool
	// Value is the recovered panic value when Panicked is true.
	Value any
	// Err is ph.ConvertPanicToError(Value) (wrapping ph.ErrPanic with the
	// panic site's stack trace), or nil when Panicked is false.
	Err error
	// Summary is a concise single-line rendering of Value suitable for
	// displaying in a host fault card.
	Summary string
	// Stack is the formatted goroutine stack captured at recovery while
	// unwinding (empty when Panicked is false).
	Stack string
}

// RunIsolated executes fn inside an atomic UI rollback boundary over the
// installed FFFI2 stream (if any), CurrentApplicationState.StateManager, the
// frame's seenIds set, and the supplied WidgetIdStacks.
//
// When fn completes normally and leaves no unclosed deferred-block capture,
// staged wire messages and databindings commit cleanly. When fn panics — or
// leaks an unclosed capture — every staged wire message, leaked capture frame,
// databinding registration, override, newly-seen widget id, and stack push is
// rolled back before returning res with Panicked set.
func RunIsolated(fn func(), stacks ...*WidgetIdStack) (res IsolateResult) {
	var cpBuf [4]WidgetIdStackCheckpoint
	cps := cpBuf[:0]
	if len(stacks) > len(cpBuf) {
		cps = make([]WidgetIdStackCheckpoint, 0, len(stacks))
	}
	for _, s := range stacks {
		cps = append(cps, s.Checkpoint())
	}

	f := typed.GetCurrentFffiVar()
	sm := CurrentApplicationState.StateManager
	if f != nil {
		f.BeginStaging()
	}
	sm.BeginStaging()
	seenIdsBeginStaging()

	committed := false
	defer func() {
		if r := recover(); r != nil {
			res.Panicked = true
			res.Value = r
			res.Summary = fmt.Sprintf("%+v", r)
			res.Stack = string(debug.Stack())
			res.Err = ph.ConvertPanicToError(r)
		}
		if !committed {
			if f != nil {
				f.RollbackStaging()
			}
			sm.RollbackStaging()
			seenIdsRollbackStaging()
			for i, s := range stacks {
				s.Restore(cps[i])
			}
		}
	}()

	fn()

	// Commit FFFI2 first: if fn returned normally while holding an unclosed
	// BeginCapture, CommitStaging panics (caught by the defer above) before
	// StateManager or seenIds commit, rolling everything back atomically.
	if f != nil {
		f.CommitStaging()
	}
	sm.CommitStaging()
	seenIdsCommitStaging()
	committed = true
	return
}
