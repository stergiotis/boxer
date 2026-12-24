package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// ScriptEnv names a scripted model for scenes (ADR-0269 M6): the service
// answers from the script instead of an endpoint. Honoured only on a host
// a scene launched, like the agent's test grants.
var ScriptEnv = env.NewString(env.Spec{
	Name:        "BOXER_LLM_SCRIPT",
	Description: "path to a scripted model (JSON lines, one reply each; \"$name\" in an argument takes the last value a tool result gave name) the llm service answers from instead of an endpoint; honoured only on a host a scene launched (headless, under a scene-* BOXER_COMPONENT mark)",
	Category:    env.CategoryLLM,
})

// ScriptedEndpoint is the endpoint a scripted model reports: loopback, so
// the service treats it as local.
const ScriptedEndpoint = "http://127.0.0.1/scripted"

// ScriptReply is one line of a script: a text answer, or one tool call.
// In Args, a string "$name" stands for the last value a tool result gave
// "name" — "$window" for the window a launch reported, "$destination" for
// what play's get_state names — since a scene cannot know them in advance.
// "$part:button Clear" stands for the part of the last window tree that
// draws the button named "Clear" (its "#12"): a position in the tree moves
// with the app's layout, a role and a name do not.
//
// DelayMs holds the reply back that long, as a slow model would, so a scene
// can look at a turn while it runs; a cancelled request stops waiting.
// StreamMs, after the delay, writes a content reply word by word over that
// long to a caller that streams (ADR-0286), so a scene can see an answer
// grow; a caller that does not stream waits it out and gets the whole.
// Reasoning is what the model reasoned before a content reply, written the
// same way over ReasoningMs, ahead of the content.
//
// Usage, when set, replaces the reply's token counts and adds what a
// server may say of its own work on the call (ADR-0420 (proposed) §SD5),
// so a scene can show a state that was held and one that was read again.
type ScriptReply struct {
	Content     string         `json:"content,omitempty"`
	Tool        string         `json:"tool,omitempty"`
	Args        jsontext.Value `json:"args,omitempty"`
	DelayMs     uint32         `json:"delayMs,omitempty"`
	StreamMs    uint32         `json:"streamMs,omitempty"`
	Reasoning   string         `json:"reasoning,omitempty"`
	ReasoningMs uint32         `json:"reasoningMs,omitempty"`
	Usage       *ScriptUsage   `json:"usage,omitempty"`
}

// ScriptUsage is what a scripted reply reports of its call: the prompt's
// tokens and how many of them were served from the server's state, and,
// where Served is set, the server's account of the call.
type ScriptUsage struct {
	In            int32  `json:"in"`
	Cached        int32  `json:"cached"`
	Served        string `json:"served,omitempty"`
	Place         string `json:"place,omitempty"`
	EvictedTokens int32  `json:"evictedTokens,omitempty"`
	QueueMs       int64  `json:"queueMs,omitempty"`
	ReadMs        int64  `json:"readMs,omitempty"`
}

// apply writes the usage onto a reply.
func (inst *ScriptUsage) apply(resp *openaichat.CompletionResponse) {
	if inst == nil {
		return
	}
	resp.InputTokens, resp.CachedInputTokens = inst.In, option.Some(inst.Cached)
	if inst.Served == "" {
		return
	}
	resp.Account = openaichat.ServerAccount{Served: option.Some(inst.Served), EvictedTokens: option.Some(inst.EvictedTokens),
		QueueMs: option.Some(inst.QueueMs), ReadTokens: option.Some(max(inst.In-inst.Cached, 0)), ReadMs: option.Some(inst.ReadMs)}
	if inst.Place != "" {
		resp.Account.Place = option.Some(inst.Place)
	}
}

// ScriptedClient answers the n-th reply of its script to a request that
// already holds n assistant messages: the conversation's position decides
// the reply, so a call that is cancelled and resent repeats its reply
// rather than skipping one. Past the end it answers that the script ended.
// Its token counts are the request's message count and one, so a client's
// count shows that a turn landed.
type ScriptedClient struct {
	replies []ScriptReply
}

var _ openaichat.StreamingClientI = (*ScriptedClient)(nil)

// ScriptError is a script that does not parse.
type ScriptError struct {
	Line   int
	Reason string
}

func (inst *ScriptError) Error() string {
	return "llm script line " + strconv.Itoa(inst.Line) + ": " + inst.Reason
}

// NewScriptedClient parses a script: one JSON object per line; blank lines
// and lines starting with # are skipped.
func NewScriptedClient(script []byte) (inst *ScriptedClient, err error) {
	inst = &ScriptedClient{}
	sc := bufio.NewScanner(bytes.NewReader(script))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	n := 0
	for sc.Scan() {
		n++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		var r ScriptReply
		if uerr := json.Unmarshal(line, &r, json.RejectUnknownMembers(true)); uerr != nil {
			return nil, &ScriptError{Line: n, Reason: uerr.Error()}
		}
		if (r.Content == "") == (r.Tool == "") {
			return nil, &ScriptError{Line: n, Reason: "a reply has either content or a tool"}
		}
		if r.StreamMs > 0 && r.Tool != "" {
			return nil, &ScriptError{Line: n, Reason: "streamMs writes content; a tool reply has none"}
		}
		if r.Reasoning != "" && r.Tool != "" {
			return nil, &ScriptError{Line: n, Reason: "reasoning goes before a content reply"}
		}
		if r.ReasoningMs > 0 && r.Reasoning == "" {
			return nil, &ScriptError{Line: n, Reason: "reasoningMs writes reasoning; the reply has none"}
		}
		inst.replies = append(inst.replies, r)
	}
	if err = sc.Err(); err != nil {
		return nil, eh.Errorf("llm script: %w", err)
	}
	return
}

// LoadScript reads and parses a script file.
func LoadScript(path string) (inst *ScriptedClient, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		err = eb.Build().Str("path", path).Errorf("llm script: %w", err)
		return
	}
	return NewScriptedClient(b)
}

// placeholder is a "$name" argument.
var placeholder = regexp.MustCompile(`"\$([A-Za-z_][A-Za-z0-9_]*)"`)

// lastValue is the JSON token the latest tool result gave name: a string,
// a number or a boolean.
func lastValue(msgs []openaichat.Message, name string) (tok string, ok bool) {
	re := regexp.MustCompile(`"` + regexp.QuoteMeta(name) + `":\s*("(?:[^"\\]|\\.)*"|-?[0-9]+(?:\.[0-9]+)?|true|false)`)
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != openaichat.ChatRoleTool {
			continue
		}
		if all := re.FindAllStringSubmatch(msgs[i].Content, -1); len(all) > 0 {
			return all[len(all)-1][1], true
		}
	}
	return
}

// partPlaceholder is a "$part:<role> <name>" argument.
var partPlaceholder = regexp.MustCompile(`"\$part:([a-z_]+) ([^"\\]+)"`)

// treePart is the JSON token of the part that draws the widget of role and
// name in the latest tool result that has one, as read_window_tree's outline
// spells its lines: `#12 button "Clear" [x,y wxh]`.
func treePart(msgs []openaichat.Message, role, name string) (tok string, ok bool) {
	re := regexp.MustCompile(`(?m)^ *(#[0-9]+(?:\.[0-9]+)?) ` + regexp.QuoteMeta(role+` "`+name+`"`) + ` `)
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != openaichat.ChatRoleTool {
			continue
		}
		if m := re.FindStringSubmatch(msgs[i].Content); m != nil {
			return strconv.Quote(m[1]), true
		}
	}
	return
}

// Complete answers the reply at the request's position.
func (inst *ScriptedClient) Complete(ctx context.Context, req openaichat.CompletionRequest) (resp openaichat.CompletionResponse, err error) {
	return inst.answer(ctx, req, nil)
}

// CompleteStream implements [openaichat.StreamingClientI]: Complete, with
// a StreamMs reply's words and a tool reply's name handed to onDelta.
func (inst *ScriptedClient) CompleteStream(ctx context.Context, req openaichat.CompletionRequest, onDelta func(openaichat.Delta)) (resp openaichat.CompletionResponse, err error) {
	return inst.answer(ctx, req, onDelta)
}

// sleep waits d or until ctx ends.
func sleep(ctx context.Context, d time.Duration) (err error) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
		err = eh.Errorf("llm script: %w", ctx.Err())
	}
	return
}

// writeWords hands text to onDelta word by word over ms; with no time to
// write it over, it writes nothing, and a caller that does not stream only
// waits.
func writeWords(ctx context.Context, text string, ms uint32, onDelta func(openaichat.Delta), delta func(string) openaichat.Delta) (err error) {
	if ms == 0 {
		return
	}
	words := strings.SplitAfter(text, " ")
	step := time.Duration(ms) * time.Millisecond / time.Duration(len(words))
	for _, w := range words {
		if err = sleep(ctx, step); err != nil {
			return
		}
		if onDelta != nil {
			onDelta(delta(w))
		}
	}
	return
}

func (inst *ScriptedClient) answer(ctx context.Context, req openaichat.CompletionRequest, onDelta func(openaichat.Delta)) (resp openaichat.CompletionResponse, err error) {
	n := 0
	for _, m := range req.Messages {
		if m.Role == openaichat.ChatRoleAssistant {
			n++
		}
	}
	resp.InputTokens, resp.OutputTokens = int32(len(req.Messages)), 1
	if n >= len(inst.replies) {
		resp.Content, resp.FinishReason = "(the script has ended)", "stop"
		return
	}
	r := inst.replies[n]
	r.Usage.apply(&resp)
	if err = sleep(ctx, time.Duration(r.DelayMs)*time.Millisecond); err != nil {
		return
	}
	if r.Tool == "" {
		if err = writeWords(ctx, r.Reasoning, r.ReasoningMs, onDelta, func(w string) openaichat.Delta { return openaichat.Delta{Reasoning: w} }); err != nil {
			return
		}
		if err = writeWords(ctx, r.Content, r.StreamMs, onDelta, func(w string) openaichat.Delta { return openaichat.Delta{Content: w} }); err != nil {
			return
		}
		resp.Content, resp.Reasoning, resp.FinishReason = r.Content, r.Reasoning, "stop"
		return
	}
	if onDelta != nil {
		onDelta(openaichat.Delta{ToolCall: r.Tool})
	}
	args := string(r.Args)
	if args == "" {
		args = "{}"
	}
	args = placeholder.ReplaceAllStringFunc(args, func(m string) string {
		if tok, ok := lastValue(req.Messages, m[2:len(m)-1]); ok {
			return tok
		}
		return m
	})
	args = partPlaceholder.ReplaceAllStringFunc(args, func(m string) string {
		p := partPlaceholder.FindStringSubmatch(m)
		if tok, ok := treePart(req.Messages, p[1], p[2]); ok {
			return tok
		}
		return m
	})
	resp.FinishReason = "tool_calls"
	resp.ToolCalls = []openaichat.ToolCall{{Id: "s" + strconv.Itoa(n), Name: r.Tool, Arguments: args}}
	return
}

// Close releases nothing.
func (inst *ScriptedClient) Close() (err error) { return }
