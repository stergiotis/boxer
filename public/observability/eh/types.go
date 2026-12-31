package eh

import (
	"reflect"
	"runtime"
	"strings"

	"github.com/fxamacker/cbor/v2"
)

// Frame represents a single stack frame with resolved file, line, and function information.
type Frame struct {
	PC        uintptr
	FuncEntry uintptr
	File      string
	Line      int
	Function  string
}

// ShortFunction returns the short (package-unqualified) function name,
// preserving method receivers and generic type arguments.
func (inst Frame) ShortFunction() string {
	fn := inst.Function
	base := fn
	if br := strings.IndexByte(fn, '['); br >= 0 {
		base = fn[:br]
	}
	start := 0
	if slash := strings.LastIndexByte(base, '/'); slash >= 0 {
		start = slash + 1
	}
	if dot := strings.IndexByte(base[start:], '.'); dot >= 0 {
		return fn[start+dot+1:]
	}
	return fn
}

// StackTrace is a slice of resolved stack frames, ordered from innermost (callee) to outermost (caller).
type StackTrace []Frame

type stack []uintptr

// resolveStack converts raw program counters into resolved stack frames
// using runtime.CallersFrames.
func resolveStack(s *stack) StackTrace {
	if s == nil || len(*s) == 0 {
		return nil
	}
	frames := runtime.CallersFrames([]uintptr(*s))
	result := make(StackTrace, 0, len(*s))
	for {
		frame, more := frames.Next()
		if frame.PC == 0 {
			break
		}
		var entry uintptr
		if frame.Func != nil {
			entry = frame.Func.Entry()
		}
		result = append(result, Frame{
			PC:        frame.PC,
			FuncEntry: entry,
			File:      frame.File,
			Line:      frame.Line,
			Function:  frame.Function,
		})
		if !more {
			break
		}
	}
	return result
}

type stackTracerI interface {
	StackTrace() StackTrace
}
type unwrapableSingleI interface {
	error
	Unwrap() error
}
type unwrapableMultiI interface {
	error
	Unwrap() []error
}

// ErrorWithStructuredDataI is an error carrying the CBOR facts eb.Build or
// ErrorfWithData attached. The facts are fixed when the error is built.
type ErrorWithStructuredDataI interface {
	error
	GetCBORStructuredData() []byte
}

// factDecMode decodes structured CBOR payloads attached by eb.Build.
// Invalid UTF-8 bytes inside string values are preserved rather than
// rejecting the whole fact map, matching ebtest.
var factDecMode = func() cbor.DecMode {
	m, err := cbor.DecOptions{
		UTF8: cbor.UTF8DecodeInvalid,
	}.DecMode()
	if err != nil {
		panic(err)
	}
	return m
}()

// hashable reports whether err can be compared and used as a map key without
// panicking. The type alone does not say: a struct with an interface field is
// a comparable type whose values may hold a slice.
func hashable(err error) bool {
	return err != nil && reflect.ValueOf(err).Comparable()
}

// sameError reports whether a and b are the same error value without panicking
// on concrete error types that are not comparable in Go (e.g. structs with
// slice or map fields).
func sameError(a, b error) bool {
	if a == nil || b == nil {
		return a == b
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb {
		return false
	}
	if hashable(a) && hashable(b) {
		return a == b
	}
	return reflect.DeepEqual(a, b)
}

// errorSet tracks visited errors during unwrap traversal without panicking on
// unhashable (non-comparable) concrete error types.
type errorSet struct {
	comparable    map[error]struct{}
	nonComparable []error
}

func (s *errorSet) add(err error) bool {
	if err == nil {
		return false
	}
	if hashable(err) {
		if s.comparable == nil {
			s.comparable = make(map[error]struct{}, 8)
		}
		if _, dup := s.comparable[err]; dup {
			return false
		}
		s.comparable[err] = struct{}{}
		return true
	}
	for _, prev := range s.nonComparable {
		if sameError(prev, err) {
			return false
		}
	}
	s.nonComparable = append(s.nonComparable, err)
	return true
}

// unwrapChildren returns the direct non-nil, non-self children of err.
func unwrapChildren(err error) []error {
	switch et := err.(type) {
	case unwrapableMultiI:
		raw := et.Unwrap()
		if len(raw) == 0 {
			return nil
		}
		out := make([]error, 0, len(raw))
		for _, child := range raw {
			if child != nil && !sameError(child, err) {
				out = append(out, child)
			}
		}
		return out
	case unwrapableSingleI:
		if child := et.Unwrap(); child != nil && !sameError(child, err) {
			return []error{child}
		}
	}
	return nil
}
