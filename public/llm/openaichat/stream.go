package openaichat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Streaming (ADR-0286 §SD1): the same request with `stream: true`, read as
// server-sent events, assembled into the response Complete gives. The
// deltas are advisory — what a consumer may show while the answer is
// written — and the assembled response is the only thing that counts.

// maxStreamToolCalls bounds the provider-supplied tool-call index on a
// streamed response so a malformed or hostile chunk cannot panic or OOM.
const maxStreamToolCalls = 1024

// Delta is one advance of a streamed answer: new content, new reasoning,
// or the name of a tool call as the provider first names it. At most one
// of the three is set per delta.
type Delta struct {
	Content   string
	Reasoning string
	ToolCall  string
}

// StreamingClientI is a provider that can stream. A [ClientI] that does not
// implement it is called with Complete and gives no deltas.
type StreamingClientI interface {
	ClientI
	// CompleteStream is Complete with onDelta called, on the caller's
	// goroutine, as the answer arrives. The response is assembled from
	// the stream; an endpoint that refuses to stream is called once more
	// without it, and onDelta is then never called.
	CompleteStream(ctx context.Context, req CompletionRequest, onDelta func(Delta)) (resp CompletionResponse, err error)
}

var _ StreamingClientI = (*Client)(nil)

// maxSSELine bounds one event line: a chunk is a few hundred bytes, and a
// tool call's arguments arrive in fragments.
const maxSSELine = 1 << 20

// The stream's chunk shapes: a choice carries a delta rather than a
// message, and a tool call arrives in fragments, by index where the
// provider sends one.
type wireStreamChunk struct {
	Id      string             `json:"id"`
	Model   string             `json:"model"`
	Choices []wireStreamChoice `json:"choices"`
	Usage   *wireUsage         `json:"usage,omitempty"`
	Timings *wireTimings       `json:"timings,omitempty"`
	State   *wireState         `json:"state,omitempty"`
	Error   *wireErrorBlock    `json:"error,omitempty"`
}

type wireStreamChoice struct {
	Index        int32           `json:"index"`
	Delta        wireStreamDelta `json:"delta"`
	FinishReason string          `json:"finish_reason"`
}

type wireStreamDelta struct {
	Content          string               `json:"content"`
	ReasoningContent string               `json:"reasoning_content"`
	Reasoning        string               `json:"reasoning"`
	ToolCalls        []wireStreamToolCall `json:"tool_calls"`
}

type wireStreamToolCall struct {
	// Index is nil where the provider sends none, as Gemini does.
	Index        *int32               `json:"index"`
	Id           string               `json:"id"`
	Type         string               `json:"type"`
	Function     wireToolCallFunction `json:"function"`
	ExtraContent jsontext.Value       `json:"extra_content"`
}

// CompleteStream implements [StreamingClientI].
func (inst *Client) CompleteStream(ctx context.Context, req CompletionRequest, onDelta func(Delta)) (resp CompletionResponse, err error) {
	if err = validateRequest(req); err != nil {
		return
	}
	if onDelta == nil {
		onDelta = func(Delta) {}
	}
	var body []byte
	body, err = inst.route.encode(req, true)
	if err != nil {
		err = eh.Errorf("encode request: %w", err)
		return
	}
	url := inst.baseUrl + "chat/completions"
	t0 := time.Now()
	var status, attempts int
	// delegated is a call handed to Complete, which observes it itself:
	// RequestStat is once per call.
	delegated := false
	if inst.observer != nil {
		defer func() {
			if delegated {
				return
			}
			inst.observer(RequestStat{Model: req.ModelId, FinishReason: resp.FinishReason, Status: status, Attempts: attempts,
				Elapsed: time.Since(t0), InputTokens: resp.InputTokens, OutputTokens: resp.OutputTokens, Err: err})
		}()
	}
	var httpResp *http.Response
	var rawBody []byte
	status, httpResp, rawBody, attempts, err = inst.openRetrying(ctx, url, contentTypeJSON, body, req.Headers)
	if err != nil {
		return
	}
	if httpResp == nil {
		// A non-2xx status with its body read. An endpoint that does not
		// stream says so with a 4xx naming the field; it is asked once
		// more for the plain call (SD1).
		if refusesStreaming(status, rawBody) {
			delegated = true
			return inst.Complete(ctx, req)
		}
		err = inst.classifyHttpError(ctx, url, status, rawBody)
		return
	}
	defer func() { _ = httpResp.Body.Close() }()
	resp, err = inst.readStream(httpResp.Body, onDelta)
	if err != nil {
		return
	}
	if isIncompleteFinishReason(resp.FinishReason) {
		err = eb.Build().Str("finishReason", resp.FinishReason).Int("outputTokens", int(resp.OutputTokens)).
			Errorf("openaichat: completion stopped early: %w", ErrIncompleteCompletion)
	}
	return
}

// validateRequest is the check Complete and CompleteStream share.
func validateRequest(req CompletionRequest) (err error) {
	if req.ModelId == "" {
		return eh.Errorf("ModelId is empty")
	}
	if len(req.Messages) == 0 {
		return eh.Errorf("Messages is empty")
	}
	for i, m := range req.Messages {
		if !m.Role.IsValid() {
			return eb.Build().Int("index", i).Uint8("role", uint8(m.Role)).Errorf("message has an invalid role")
		}
		if m.Role == ChatRoleTool && m.ToolCallId == "" {
			return eb.Build().Int("index", i).Errorf("tool message is missing ToolCallId")
		}
	}
	return
}

// refusesStreaming reads a 4xx as "this endpoint does not stream" when its
// body names the field in a parameter-rejection context rather than an
// unrelated error that merely mentions the word "stream".
func refusesStreaming(status int, raw []byte) bool {
	if status != http.StatusBadRequest && status != http.StatusUnprocessableEntity && status != http.StatusNotImplemented {
		return false
	}
	low := bytes.ToLower(raw)
	if !bytes.Contains(low, []byte("stream")) {
		return false
	}
	for _, hint := range [][]byte{
		[]byte("unsupported"), []byte("not supported"), []byte("not_supported"),
		[]byte("unrecognized"), []byte("unknown"), []byte("invalid"),
		[]byte("cannot"), []byte("disabled"), []byte("not allowed"),
		[]byte("not implemented"),
	} {
		if bytes.Contains(low, hint) {
			return true
		}
	}
	return status == http.StatusNotImplemented
}

// openRetrying opens the streaming exchange with the retry policy of the
// plain call, up to the first byte of a 2xx body: a transient status or a
// transport failure before the stream begins is retried, and once the
// stream has begun nothing is. A 2xx returns the open response; a non-2xx
// returns its status and body, read, with resp nil.
func (inst *Client) openRetrying(ctx context.Context, url string, contentType string, body []byte, headers map[string]string) (status int, resp *http.Response, raw []byte, attempts int, err error) {
	maxAttempts := max(inst.retry.MaxAttempts, 1)
	for attempt := 1; ; attempt++ {
		attempts = attempt
		var retryAfter time.Duration
		status, resp, raw, retryAfter, err = inst.open(ctx, url, contentType, body, headers)
		if resp != nil {
			return
		}
		if attempt >= maxAttempts || !retryable(status, err) {
			return
		}
		timer := time.NewTimer(inst.backoff(attempt, retryAfter))
		select {
		case <-ctx.Done():
			timer.Stop()
			err = eb.Build().Str("url", url).Errorf("openaichat: context done during retry backoff: %w", ctx.Err())
			return
		case <-timer.C:
		}
	}
}

// open is one attempt: on a 2xx the response is returned open for the
// stream reader; otherwise its body is read and returned as send does.
func (inst *Client) open(ctx context.Context, url string, contentType string, body []byte, headers map[string]string) (status int, resp *http.Response, raw []byte, retryAfter time.Duration, err error) {
	httpReq, rerr := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if rerr != nil {
		err = eh.Errorf("new request: %w: %w", errRequestBuild, rerr)
		return
	}
	setHeaders(httpReq, headers)
	httpReq.Header.Set("Content-Type", contentType)
	httpReq.Header.Set("Accept", "text/event-stream")
	if inst.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+inst.apiKey)
	}
	httpResp, derr := inst.httpClient.Do(httpReq)
	if derr != nil {
		err = eb.Build().Str("url", url).Errorf("http do: %w", derr)
		return
	}
	status = httpResp.StatusCode
	retryAfter = parseRetryAfter(httpResp.Header.Get("Retry-After"))
	if status >= 200 && status < 300 {
		resp = httpResp
		return
	}
	defer func() { _ = httpResp.Body.Close() }()
	reader := io.Reader(httpResp.Body)
	if inst.maxResponseBytes > 0 {
		reader = io.LimitReader(httpResp.Body, inst.maxResponseBytes+1)
	}
	if raw, err = io.ReadAll(reader); err != nil {
		err = eh.Errorf("read body: %w", err)
		return
	}
	if inst.maxResponseBytes > 0 && int64(len(raw)) > inst.maxResponseBytes {
		err = eb.Build().Str("url", url).Int("status", status).Int64("maxResponseBytes", inst.maxResponseBytes).Errorf("read body: %w", ErrResponseTooLarge)
	}
	return
}

// streamToolCall is one tool call as its fragments accumulate.
type streamToolCall struct {
	id, name, extra string
	args            strings.Builder
}

// streamToolCallFor is the call a fragment belongs to, appended to calls
// when the fragment begins one. A fragment with an index belongs to the call
// at it, which the caller has checked to be in range. One without an index
// belongs to the call of its id; with no id either, it continues the last
// call, unless it names a function and the last call already has a name.
func streamToolCallFor(calls []*streamToolCall, tc wireStreamToolCall) (all []*streamToolCall, c *streamToolCall) {
	all = calls
	if tc.Index != nil {
		for int(*tc.Index) >= len(all) {
			all = append(all, &streamToolCall{})
		}
		c = all[*tc.Index]
		return
	}
	if tc.Id != "" {
		for _, known := range all {
			if known.id == tc.Id {
				c = known
				return
			}
		}
	} else if len(all) > 0 {
		last := all[len(all)-1]
		if tc.Function.Name == "" || last.name == "" {
			c = last
			return
		}
	}
	c = &streamToolCall{}
	all = append(all, c)
	return
}

// readStream reads the events and assembles the response. Content and the
// two reasoning fields accumulate as the plain response carries them, so
// the route's reasoning split runs once, over the whole; the deltas hand
// the raw pieces on as they come.
func (inst *Client) readStream(r io.Reader, onDelta func(Delta)) (resp CompletionResponse, err error) {
	var content, reasoningContent, reasoning strings.Builder
	var calls []*streamToolCall
	var usage *wireUsage
	var timings *wireTimings
	var state *wireState
	var finish, id, model string
	_, err = inst.readSSE(r, func(payload []byte) (ferr error) {
		var chunk wireStreamChunk
		if ferr = json.Unmarshal(payload, &chunk); ferr != nil {
			ferr = eb.Build().Str("rawSnippet", snippet(string(payload), 256)).Errorf("decode stream chunk: %w", ferr)
			return
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			ferr = eb.Build().Str("type", chunk.Error.Type).Errorf("openaichat: the stream reported an error: %s", chunk.Error.Message) //boxer:lint disable=CS013 reason="the provider's message is what a chat transcript shows of the failure, as text; HTTPError keeps it in the text for the same reason"
			return
		}
		if chunk.Id != "" {
			id = chunk.Id
		}
		if chunk.Model != "" {
			model = chunk.Model
		}
		if chunk.Usage != nil {
			usage = chunk.Usage
		}
		if chunk.Timings != nil {
			timings = chunk.Timings
		}
		if chunk.State != nil {
			state = chunk.State
		}
		for _, ch := range chunk.Choices {
			if ch.Index != 0 {
				continue
			}
			d := ch.Delta
			if d.Content != "" {
				content.WriteString(d.Content)
				onDelta(Delta{Content: d.Content})
			}
			if d.ReasoningContent != "" {
				reasoningContent.WriteString(d.ReasoningContent)
				onDelta(Delta{Reasoning: d.ReasoningContent})
			}
			if d.Reasoning != "" {
				reasoning.WriteString(d.Reasoning)
				onDelta(Delta{Reasoning: d.Reasoning})
			}
			for _, tc := range d.ToolCalls {
				if tc.Index != nil && (*tc.Index < 0 || *tc.Index >= maxStreamToolCalls) {
					ferr = eb.Build().Int32("index", *tc.Index).Int("max", maxStreamToolCalls).Errorf("openaichat: stream tool call index out of range")
					return
				}
				var c *streamToolCall
				calls, c = streamToolCallFor(calls, tc)
				if tc.Id != "" {
					c.id = tc.Id
				}
				if tc.Function.Name != "" && c.name == "" {
					c.name = tc.Function.Name
					onDelta(Delta{ToolCall: c.name})
				}
				c.args.WriteString(tc.Function.Arguments)
				if extra := fromWireExtraContent(tc.ExtraContent); extra != "" {
					c.extra = extra
				}
			}
			if ch.FinishReason != "" {
				finish = ch.FinishReason
			}
		}
		return
	})
	if err != nil {
		return
	}
	if finish == "" && content.Len() == 0 && reasoningContent.Len() == 0 && reasoning.Len() == 0 && len(calls) == 0 {
		err = eh.Errorf("openaichat: the stream carried no choices")
		return
	}
	cleanContent, thought := inst.route.reasoningOf(content.String(), reasoningContent.String(), reasoning.String())
	resp = CompletionResponse{Content: cleanContent, Reasoning: thought, FinishReason: finish, Id: id, Model: model}
	for _, c := range calls {
		resp.ToolCalls = append(resp.ToolCalls, ToolCall{Id: c.id, Name: c.name, Arguments: c.args.String(), ExtraContent: c.extra})
	}
	if usage != nil {
		resp.InputTokens, resp.OutputTokens = usage.PromptTokens, usage.CompletionTokens
		if d := usage.PromptTokensDetails; d != nil && d.CachedTokens != nil {
			resp.CachedInputTokens = option.Some(*d.CachedTokens)
		}
		if d := usage.CompletionTokensDetails; d != nil && d.ReasoningTokens != nil {
			resp.ReasoningTokens = option.Some(*d.ReasoningTokens)
		}
	}
	resp.Account = serverAccount(timings, state)
	if finish == "" {
		// A stream that closed mid-answer: the answer is what arrived,
		// and it did not finish normally.
		resp.FinishReason = "length"
	}
	return
}

// readSSE reads server-sent events from r and hands each event's data to
// onData, until the DONE sentinel, the end of the body or an error. Lines
// end at CRLF, LF or a bare CR, as the format allows. Comments and the
// event, id and retry fields are skipped; a body past maxResponseBytes is
// ErrResponseTooLarge. A stream that ends without the sentinel still hands
// over its last event; done says whether the sentinel came.
func (inst *Client) readSSE(r io.Reader, onData func(payload []byte) error) (done bool, err error) {
	var lr *io.LimitedReader
	if inst.maxResponseBytes > 0 {
		lr = &io.LimitedReader{R: r, N: inst.maxResponseBytes + 1}
		r = lr
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxSSELine)
	sc.Split(scanSSELines)
	var data bytes.Buffer
	flush := func() (stop bool, ferr error) {
		if data.Len() == 0 {
			return
		}
		payload := bytes.TrimSpace(data.Bytes())
		data.Reset()
		if bytes.Equal(payload, []byte("[DONE]")) {
			return true, nil
		}
		return false, onData(payload)
	}
	for sc.Scan() {
		if lr != nil && lr.N == 0 {
			err = eb.Build().Int64("maxResponseBytes", inst.maxResponseBytes).Errorf("read stream: %w", ErrResponseTooLarge)
			return
		}
		line := sc.Bytes()
		switch {
		case len(line) == 0:
			// A blank line ends the event.
			if done, err = flush(); err != nil || done {
				break
			}
			continue
		case bytes.HasPrefix(line, []byte(":")):
			// A comment, which some servers send as a keep-alive.
			continue
		case bytes.HasPrefix(line, []byte("data:")):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.Write(bytes.TrimPrefix(bytes.TrimPrefix(line, []byte("data:")), []byte(" ")))
			continue
		default:
			// event:, id:, retry: — the event type, where a server sends
			// one, is also in the data.
			continue
		}
		break
	}
	if err != nil {
		return
	}
	if lr != nil && lr.N == 0 {
		err = eb.Build().Int64("maxResponseBytes", inst.maxResponseBytes).Errorf("read stream: %w", ErrResponseTooLarge)
		return
	}
	if !done {
		if serr := sc.Err(); serr != nil {
			err = eh.Errorf("read stream: %w", serr)
			return
		}
		// A stream that ended without [DONE]: the last event may still be
		// pending.
		if _, err = flush(); err != nil {
			return
		}
	}
	return
}

// scanSSELines is bufio.ScanLines with a bare CR also ending a line: an
// event stream's lines end at CRLF, LF or CR.
func scanSSELines(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		if data[i] == '\n' {
			return i + 1, data[:i], nil
		}
		// A CR: one more byte says whether an LF belongs to it.
		if i+1 < len(data) {
			if data[i+1] == '\n' {
				return i + 2, data[:i], nil
			}
			return i + 1, data[:i], nil
		}
		if atEOF {
			return i + 1, data[:i], nil
		}
		return 0, nil, nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}
