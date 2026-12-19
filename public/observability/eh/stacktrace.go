package eh

import (
	"bytes"
	"encoding/binary"
)

func toBinaryRepresentation(st StackTrace) []byte {
	l := len(st)
	r := make([]byte, 0, l*8)
	for i := l - 1; i >= 0; i-- {
		r = binary.LittleEndian.AppendUint64(r, uint64(st[i].PC))
	}
	return r
}

func isSubStack(binRepStackA []byte, binRepStackB []byte) bool {
	a := len(binRepStackA)
	b := len(binRepStackB)
	if a >= b {
		return false
	}
	return bytes.Equal(binRepStackA, binRepStackB[:a])
}

// sameFrameFunc reports whether two stack frames belong to the same function.
// Prefers resolved FuncEntry when present, falling back to Function name or PC.
func sameFrameFunc(a, b Frame) bool {
	if a.FuncEntry != 0 && b.FuncEntry != 0 {
		return a.FuncEntry == b.FuncEntry
	}
	if a.Function != "" && b.Function != "" {
		return a.Function == b.Function
	}
	return a.PC == b.PC
}

// isChainSubStack reports whether shorter stack a belongs to the same call
// chain as longer-or-equal stack b: all outer frames [0..m-2] match by exact
// call-site PC, and the leaf frame [m-1] belongs to the same function (since
// CALL callee and CALL eh.Errorf occupy distinct PCs inside the wrapping
// function). Only for output that names each error's own location besides the
// merged stack, as [FormatErrorWithStack] does: the merged leaf frame is one
// of the two call sites.
func isChainSubStack(a StackTrace, repA []byte, b StackTrace, repB []byte) bool {
	la, lb := len(a), len(b)
	if la == 0 || la > lb {
		return false
	}
	if la > 1 {
		prefixBytes := (la - 1) * 8
		if !bytes.Equal(repA[:prefixBytes], repB[:prefixBytes]) {
			return false
		}
	}
	// StackTrace is innermost-first (index 0 = leaf), so the frame at depth
	// la-1 from the root in b sits at index lb-la.
	return sameFrameFunc(a[0], b[lb-la])
}
