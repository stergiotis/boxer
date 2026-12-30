package extbin

import (
	"strings"
	"sync"
)

// Tail keeps the last bytes written to it: a program's error output, worth
// reporting when the program fails and not worth unbounded memory. It is a
// Cmd's Stderr that may be read before the program was waited for. Set Max
// before the first write.
type Tail struct {
	// Max is how many bytes are kept.
	Max int

	mu  sync.Mutex
	buf []byte
}

// Write implements [io.Writer]. It never fails.
func (inst *Tail) Write(p []byte) (n int, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	kept := p[max(0, len(p)-inst.Max):]
	if over := len(inst.buf) + len(kept) - inst.Max; over > 0 {
		inst.buf = inst.buf[:copy(inst.buf, inst.buf[over:])]
	}
	inst.buf = append(inst.buf, kept...)
	return len(p), nil
}

// String is what is kept, without white space around it and as valid UTF-8
// also where the cut went through a character.
func (inst *Tail) String() (s string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return strings.TrimSpace(strings.ToValidUTF8(string(inst.buf), "?"))
}
