package logging

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"sync"

	"github.com/stergiotis/boxer/public/observability/eh"
)

// JsonIndentLogger re-encodes each zerolog event through one jsontext
// encoder. Write is safe for concurrent use — zerolog calls it from every
// goroutine that logs, and the encoder is a state machine that interleaved
// writes would leave mid-value for good.
type JsonIndentLogger struct {
	mu     sync.Mutex
	Out    io.Writer
	enc    *jsontext.Encoder
	Prefix string
	Indent string
}

func (inst *JsonIndentLogger) Write(p []byte) (n int, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	var v any
	v, err = UnmarshallZerologMsg(p)
	if err != nil {
		err = eh.Errorf("unable to unmarshall zerolog msg: %w", err)
		return
	}

	enc := inst.enc
	if enc == nil {
		if inst.Indent != "" || inst.Prefix != "" {
			enc = jsontext.NewEncoder(inst.Out,
				jsontext.EscapeForHTML(false),
				jsontext.EscapeForJS(false),
				jsontext.Multiline(true),
				jsontext.WithIndent(inst.Indent),
				jsontext.WithIndentPrefix(inst.Prefix),
			)
		} else {
			enc = jsontext.NewEncoder(inst.Out,
				jsontext.EscapeForHTML(false),
				jsontext.EscapeForJS(false),
			)
		}
		inst.enc = enc
	}

	err = json.MarshalEncode(enc, v, json.DefaultOptionsV2())
	if err != nil {
		// An event that failed part-way leaves the encoder inside it; start
		// the next one on a fresh encoder rather than failing it too.
		inst.enc = nil
		return 0, err
	}
	return len(p), nil
}

var _ io.Writer = (*JsonIndentLogger)(nil)

func NewJsonIndentLogger(out io.Writer) *JsonIndentLogger {
	return &JsonIndentLogger{
		Out:    out,
		Prefix: "",
		Indent: "  ",
	}
}
