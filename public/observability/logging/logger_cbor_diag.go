package logging

import (
	"io"
	"sync"

	"github.com/fxamacker/cbor/v2"
	"github.com/stergiotis/boxer/public/observability/eh"
)

// CborDiagLogger renders each zerolog event in RFC 8949 CBOR diagnostic
// notation. Write is safe for concurrent use.
type CborDiagLogger struct {
	mu  sync.Mutex
	Out io.StringWriter
}

func (inst *CborDiagLogger) Write(p []byte) (n int, err error) {
	raw, err := convertToCBOR(p)
	if err != nil {
		return 0, eh.Errorf("unable to convert to cbor: %w", err)
	}
	diag, err := cbor.Diagnose(raw)
	if err != nil {
		return 0, eh.Errorf("unable to convert to cbor diag: %w", err)
	}
	inst.mu.Lock()
	defer inst.mu.Unlock()
	if _, err = inst.Out.WriteString(diag + "\n"); err != nil {
		return 0, err
	}
	return len(p), nil
}

var _ io.Writer = (*CborDiagLogger)(nil)

func NewCborDiagLogger(out io.StringWriter) *CborDiagLogger {
	return &CborDiagLogger{Out: out}
}
