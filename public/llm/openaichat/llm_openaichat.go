// Package openaichat is an OpenAI-compatible chat-completions client. It
// targets any backend that speaks the /v1/chat/completions wire shape — LM
// Studio (local), Ollama (local), Google AI Studio / Gemini (remote), and
// litellm-bridged providers. Callers should depend on ClientI rather than
// the concrete Client.
//
// EnableThinking maps to the Qwen-style chat_template_kwargs.enable_thinking
// passthrough. LM Studio's bundled Qwen 3.x chat template currently ignores
// this kwarg: reasoning always runs, and the visible answer only appears
// after the model finishes thinking. Callers targeting Qwen must size
// MaxTokens to cover reasoning + answer (typical floor: 2048-4096); when the
// budget is too small the provider returns finish_reason="length" and Complete
// reports ErrIncompleteCompletion rather than silently handing back a
// truncated answer. Reasoning text is surfaced separately in
// CompletionResponse.Reasoning so downstream parsing can ignore it.
//
// NumCtx is an opt-in Ollama extension (options.num_ctx). Leave it zero for
// OpenAI / Gemini endpoints, which reject the unknown options field.
//
// Tools / ToolChoice, ResponseFormat, Seed, and Stop map to the standard
// chat-completions fields and are all opt-in (a zero value is omitted from the
// wire). Tool calls come back on CompletionResponse.ToolCalls alongside
// FinishReason "tool_calls". ResponseFormat stays in the OpenAI response_format
// shape — Ollama's native top-level "format" field is out of scope. Extra
// merges provider-specific members (llama.cpp sampler knobs and the like)
// verbatim into the top-level request object for backends that accept them.
// System messages after the conversation's first non-system turn are not sent
// as role=system: many chat templates (Qwen's among them) accept a system
// message only at the start and the provider answers HTTP 400. Each such
// message travels as a note at the head of the next user turn, or as a user
// turn of its own when no user turn follows; the leading system messages are
// joined into one. The caller's Messages are not modified.
// Message.Images attaches images to a turn; such a message is sent in the
// multi-part content form (a text part, then one image_url part per image as
// a base64 data URL), which vision models on these endpoints read and text-only
// models refuse — the refusal is the provider's to make.
//
// Transport: by default Complete and ListModels perform a single round-trip.
// WithRetry enables bounded exponential backoff with jitter (honoring
// Retry-After) on HTTP 429 / 5xx and network errors only — never on 4xx or
// caller-context cancellation. Non-2xx responses are classified into the Err*
// sentinels for errors.Is branching. WithMaxResponseBytes caps the response
// body (default 32 MiB; 0 = unlimited), WithHTTPClient overrides the transport
// (proxy / TLS), and WithObserver receives a per-call RequestStat. The default
// client has no timeout, so request lifetime is bounded by the caller's context.
package openaichat

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ChatRoleE labels one message in the OpenAI chat-completions schema.
type ChatRoleE uint8

const (
	ChatRoleSystem    ChatRoleE = 1
	ChatRoleUser      ChatRoleE = 2
	ChatRoleAssistant ChatRoleE = 3
	ChatRoleTool      ChatRoleE = 4
)

func (inst ChatRoleE) String() (s string) {
	switch inst {
	case ChatRoleSystem:
		s = "system"
	case ChatRoleUser:
		s = "user"
	case ChatRoleAssistant:
		s = "assistant"
	case ChatRoleTool:
		s = "tool"
	}
	return
}

// IsValid reports whether inst is one of the known chat roles. The zero value
// is not valid; Complete rejects messages carrying an unknown role rather than
// emitting an empty "role" the provider would reject.
func (inst ChatRoleE) IsValid() (ok bool) {
	switch inst {
	case ChatRoleSystem, ChatRoleUser, ChatRoleAssistant, ChatRoleTool:
		ok = true
	}
	return
}

// Message is one chat turn. For a role=tool result, set ToolCallId to the id of
// the call being answered. For a role=assistant turn that requested tools,
// ToolCalls carries those calls so the conversation can be replayed verbatim on
// the next request.
type Message struct {
	Role       ChatRoleE
	Content    string
	ToolCallId string     // role=tool: the call this message answers
	ToolCalls  []ToolCall // role=assistant: tool calls to echo back
	// Reasoning is the reasoning the turn came with (role=assistant).
	// Whether a request carries it is the route's ([Route.ReasoningReplay]);
	// under the default route it is not sent.
	Reasoning string
	// Images are sent with the turn, after its text (role=user). Empty keeps
	// the plain string content every endpoint accepts.
	Images []Image
}

// Image is one picture attached to a message: its media type ("image/png",
// "image/jpeg") and its encoded bytes, which travel as a base64 data URL.
type Image struct {
	MediaType string
	Data      []byte
}

// Tool declares a function the model may call. Parameters is the function's
// argument schema as raw JSON (a JSON Schema object); leave it empty for a
// no-argument function.
type Tool struct {
	Name        string
	Description string
	Parameters  jsontext.Value
}

// ToolCall is a single function call the model decided to make. Arguments is
// the raw JSON string the model emitted; it is not validated here.
type ToolCall struct {
	Id        string
	Name      string
	Arguments string
	// ExtraContent is the call's extra_content member as the provider sent
	// it: a JSON value this package does not read, empty when there was
	// none. It goes back with the call. Gemini carries a call's thought
	// signature in it and refuses a conversation that lost one.
	ExtraContent string `json:",omitempty"`
}

// ResponseFormat constrains the model's output. Type is "json_object" (valid
// JSON, no schema) or "json_schema" (schema-constrained, which also requires
// Name and Schema). Construct via JSONObjectFormat / JSONSchemaFormat.
type ResponseFormat struct {
	Type   string
	Name   string
	Schema jsontext.Value
	Strict bool
}

// JSONObjectFormat requests plain JSON-object output (OpenAI "json mode").
func JSONObjectFormat() *ResponseFormat {
	return &ResponseFormat{Type: "json_object"}
}

// JSONSchemaFormat requests schema-constrained output. name labels the schema;
// schema is the JSON Schema as raw JSON; strict requests strict adherence.
func JSONSchemaFormat(name string, schema jsontext.Value, strict bool) *ResponseFormat {
	return &ResponseFormat{Type: "json_schema", Name: name, Schema: schema, Strict: strict}
}

// CompletionRequest is the chat-completions input. EnableThinking toggles
// reasoning mode on models that support it (Qwen 3.x via the chat template);
// it is silently ignored elsewhere. NumCtx forwards Ollama's options.num_ctx
// when non-zero; OpenAI / Gemini callers must leave it zero.
//
// Temperature is a pointer so the caller can request deterministic sampling: a
// nil Temperature lets the provider apply its own default, while a non-nil
// value — including a pointer to 0 — is sent verbatim. (A bare float32 could
// not distinguish "unset" from "0", and 0 is the value greedy decoding needs.)
// Seed pairs with Temperature=0 for reproducibility where the provider honors
// it. ToolChoice is "auto" / "none" / "required", or a function name to force
// that one tool.
//
// ReasoningEffort is sent verbatim as reasoning_effort, the OpenAI
// chat-completions member that sets how much a reasoning model thinks
// ("none", "minimal", "low", "medium", "high", "xhigh", "max"; each model
// accepts a subset). Empty omits it and leaves the provider's default; a
// provider that does not know the member may reject the request.
//
// Extra carries provider-specific request members that have no first-class
// field — for example llama.cpp server sampler knobs (dry_multiplier, top_k,
// min_p). Members are merged verbatim into the top level of the wire request;
// a key that collides with a member the encoder emits fails the encode rather
// than silently overriding it. Leave it nil for providers that reject unknown
// fields (Gemini's OpenAI-compat shim does).
//
// Headers are HTTP headers sent with the request, outside its body — for
// example a header that names the conversation a request belongs to, for a
// server that keeps state per name. The client's own Content-Type, Accept and Authorization
// win over a header of the same name here.
type CompletionRequest struct {
	ModelId         string
	Messages        []Message
	Temperature     *float32
	MaxTokens       int32
	NumCtx          int32
	Seed            *int64
	Stop            []string
	EnableThinking  bool
	ReasoningEffort string
	Tools           []Tool
	ToolChoice      string
	ResponseFormat  *ResponseFormat
	Extra           map[string]any
	Headers         map[string]string
}

// CompletionResponse is the decoded result of a single completion. FinishReason
// is the provider's verbatim stop reason ("stop", "length", "content_filter",
// "tool_calls", …). When it marks an incomplete answer Complete returns
// ErrIncompleteCompletion with this response still populated. ToolCalls is set
// when the model requested function calls (FinishReason "tool_calls").
type CompletionResponse struct {
	Content      string     // visible assistant message
	Reasoning    string     // raw reasoning trace (reasoning_content / inline tags)
	FinishReason string     // provider stop reason, verbatim
	ToolCalls    []ToolCall // function calls the model requested, if any
	InputTokens  int32
	OutputTokens int32 // includes reasoning tokens for reasoning models
	// CachedInputTokens is the part of InputTokens the provider served from
	// its prompt cache, and ReasoningTokens the part of OutputTokens spent
	// reasoning — each absent when the provider does not report it, which is
	// not the same as zero.
	CachedInputTokens option.Option[int32]
	ReasoningTokens   option.Option[int32]
	// Id is the provider's id for the completion and Model the model name it
	// answered with — the keys into the provider's own records. Either is
	// empty when the provider sent none.
	Id    string
	Model string
	// Account is what the server said about its own work on the
	// completion, the zero value when it said nothing.
	Account ServerAccount
}

// Error sentinels for errors.Is branching. Complete wraps the matching one
// based on the HTTP status; the wrapped error keeps the structured context
// (status, provider message, available models on 400/404).
var (
	// ErrIncompleteCompletion: finish_reason marked the answer truncated
	// (token budget) or withheld (content filter), not completed normally.
	ErrIncompleteCompletion = errors.New("openaichat: completion did not finish normally")
	// ErrRateLimited: HTTP 429.
	ErrRateLimited = errors.New("openaichat: rate limited")
	// ErrAuth: HTTP 401 / 403.
	ErrAuth = errors.New("openaichat: authentication failed")
	// ErrPaymentRequired: HTTP 402 — the account is out of credit or quota.
	// Not retried: the same request draws the same answer until it is
	// topped up.
	ErrPaymentRequired = errors.New("openaichat: payment required")
	// ErrModelNotFound: HTTP 404 (typically a typo'd ModelId or wrong baseUrl).
	ErrModelNotFound = errors.New("openaichat: model or endpoint not found")
	// ErrBadRequest: HTTP 400 / 422 and other 4xx.
	ErrBadRequest = errors.New("openaichat: bad request")
	// ErrServer: HTTP 5xx.
	ErrServer = errors.New("openaichat: server error")
	// ErrResponseTooLarge: the body exceeded WithMaxResponseBytes. Not
	// retried — the same request draws the same answer.
	ErrResponseTooLarge = errors.New("openaichat: response exceeds the byte limit")
)

// errRequestBuild marks a request that could not be constructed (a
// malformed URL); retrying cannot change the outcome.
var errRequestBuild = errors.New("openaichat: request could not be built")

// RetryPolicy bounds the retry loop. MaxAttempts counts the first try, so <=1
// disables retries. Delays grow exponentially from BaseDelay (full jitter),
// capped at MaxDelay; a provider Retry-After header overrides the computed
// delay. Construct a sane default via DefaultRetryPolicy.
type RetryPolicy struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
}

// DefaultRetryPolicy is 4 attempts, 500ms base, 30s cap.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{MaxAttempts: 4, BaseDelay: 500 * time.Millisecond, MaxDelay: 30 * time.Second}
}

// RequestStat is delivered to a WithObserver callback once per Complete call,
// after the final attempt, regardless of outcome.
type RequestStat struct {
	Model        string
	FinishReason string
	Status       int // HTTP status of the final attempt; 0 if no response
	Attempts     int
	Elapsed      time.Duration
	InputTokens  int32
	OutputTokens int32
	Err          error
}

type ClientI interface {
	Complete(ctx context.Context, req CompletionRequest) (resp CompletionResponse, err error)
	Close() (err error)
}

// Client speaks OpenAI's /v1/chat/completions over HTTP. Zero-value usage is
// invalid; construct via NewClient.
type Client struct {
	baseUrl          string
	apiKey           string
	httpClient       *http.Client
	ownsHTTPClient   bool
	retry            RetryPolicy
	maxResponseBytes int64
	observer         func(RequestStat)
	// route is the endpoint's declared capabilities; the zero value is the
	// package's unconditional behaviour.
	route Route
}

var _ ClientI = (*Client)(nil)

const defaultMaxResponseBytes = 32 << 20 // 32 MiB

// contentTypeJSON labels a completion's request body.
const contentTypeJSON = "application/json"

// Option configures a Client at construction.
type Option func(*Client)

// WithHTTPClient injects a custom *http.Client — for a proxy, TLS settings, or
// a test transport. A nil client is ignored. The default client has no timeout;
// request lifetime is bounded by the caller's context. The caller keeps the
// injected client: Close leaves its connections alone.
func WithHTTPClient(hc *http.Client) Option {
	return func(inst *Client) {
		if hc != nil {
			inst.httpClient = hc
			inst.ownsHTTPClient = false
		}
	}
}

// WithRetry enables bounded retries with exponential backoff. Retries apply
// only to HTTP 429 / 5xx and network errors; 4xx and caller-context
// cancellation are never retried. Disabled by default.
func WithRetry(p RetryPolicy) Option {
	return func(inst *Client) { inst.retry = p }
}

// WithMaxResponseBytes caps the response body read from the server. A value of
// 0 (or negative) means unlimited. Default: 32 MiB.
func WithMaxResponseBytes(n int64) Option {
	return func(inst *Client) { inst.maxResponseBytes = n }
}

// WithObserver registers a callback invoked once per Complete with timing,
// token, and outcome stats. Keep it cheap and non-blocking.
func WithObserver(fn func(RequestStat)) Option {
	return func(inst *Client) { inst.observer = fn }
}

func NewClient(baseUrl string, apiKey string, opts ...Option) (inst *Client, err error) {
	if baseUrl == "" {
		err = eh.Errorf("openaichat: baseUrl is empty")
		return
	}
	if !strings.HasSuffix(baseUrl, "/") {
		baseUrl = baseUrl + "/"
	}
	inst = &Client{
		baseUrl:          baseUrl,
		apiKey:           apiKey,
		httpClient:       defaultHTTPClient(),
		ownsHTTPClient:   true,
		retry:            RetryPolicy{MaxAttempts: 1}, // retries opt-in via WithRetry
		maxResponseBytes: defaultMaxResponseBytes,
	}
	for _, opt := range opts {
		opt(inst)
	}
	return
}

// defaultHTTPClient clones the stdlib default transport and widens the
// per-host idle-connection pool (default 2) so fan-out callers reuse
// keep-alive connections instead of churning them. No timeout — context bound.
func defaultHTTPClient() (c *http.Client) {
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		cloned := tr.Clone()
		cloned.MaxIdleConnsPerHost = 32
		c = &http.Client{Transport: cloned}
		return
	}
	c = &http.Client{}
	return
}

// wireMessage / wireRequest / wireResponse / wireUsage mirror the OpenAI
// chat-completions JSON shape that LM Studio / Ollama / Gemini all expose.
// Wire types stay internal so callers depend on Message / CompletionRequest
// / CompletionResponse instead.

// ReasoningContent and Reasoning are the two spellings providers use for
// the reasoning trace: reasoning_content (LM Studio, DeepSeek, older vLLM)
// and reasoning (Ollama's /v1, OpenRouter, newer vLLM).
type wireMessage struct {
	Role             string         `json:"role"`
	Content          string         `json:"content"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	Reasoning        string         `json:"reasoning,omitempty"`
	ToolCalls        []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallId       string         `json:"tool_call_id,omitempty"`
}

// wireOutMessage is a message as a request carries it: the same members as
// wireMessage, but Content is either the plain string or, when the message
// has images, the array of content parts.
type wireOutMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
	// ReasoningContent is set, possibly to the empty string, on the
	// assistant messages of a route that replays reasoning, and is absent
	// otherwise.
	ReasoningContent *string        `json:"reasoning_content,omitzero"`
	ToolCalls        []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallId       string         `json:"tool_call_id,omitempty"`
}

type wireTextPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type wireImagePart struct {
	Type     string       `json:"type"`
	ImageUrl wireImageUrl `json:"image_url"`
}

type wireImageUrl struct {
	Url string `json:"url"`
}

type wireToolCall struct {
	Id       string               `json:"id"`
	Type     string               `json:"type"`
	Function wireToolCallFunction `json:"function"`
	// ExtraContent is [ToolCall.ExtraContent].
	ExtraContent jsontext.Value `json:"extra_content,omitzero"`
}

type wireToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireTool struct {
	Type     string           `json:"type"`
	Function wireToolFunction `json:"function"`
}

type wireToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  jsontext.Value `json:"parameters,omitempty"`
}

type wireResponseFormat struct {
	Type       string          `json:"type"`
	JSONSchema *wireJSONSchema `json:"json_schema,omitempty"`
}

type wireJSONSchema struct {
	Name   string         `json:"name"`
	Schema jsontext.Value `json:"schema,omitempty"`
	Strict bool           `json:"strict,omitzero"`
}

type wireOptions struct {
	NumCtx int32 `json:"num_ctx,omitzero"`
}

// wireRequest mirrors the OpenAI chat-completions request. MaxTokens uses
// omitzero because encoding/json/v2's omitempty does not drop a numeric zero
// (only empty strings / slices / maps): Gemini's OpenAI-compat shim rejects
// max_tokens=0 with "max_output_tokens must be positive". Temperature is a
// pointer with omitempty so a nil value is omitted (provider default) while a
// non-nil pointer — even to 0 — is sent verbatim; an omitzero numeric would
// instead swallow an intentional temperature=0.
type wireRequest struct {
	Model              string              `json:"model"`
	Messages           []wireOutMessage    `json:"messages"`
	Temperature        *float32            `json:"temperature,omitempty"`
	MaxTokens          int32               `json:"max_tokens,omitzero"`
	Seed               *int64              `json:"seed,omitempty"`
	Stop               []string            `json:"stop,omitempty"`
	Stream             bool                `json:"stream"`
	StreamOptions      *wireStreamOptions  `json:"stream_options,omitempty"`
	Options            *wireOptions        `json:"options,omitempty"`
	ChatTemplateKwargs map[string]any      `json:"chat_template_kwargs,omitempty"`
	ReasoningEffort    string              `json:"reasoning_effort,omitempty"`
	ResponseFormat     *wireResponseFormat `json:"response_format,omitempty"`
	Tools              []wireTool          `json:"tools,omitempty"`
	ToolChoice         any                 `json:"tool_choice,omitempty"`
	// Extra flattens into the enclosing object (json/v2 inline fallback); a
	// key duplicating an emitted member makes Marshal fail with a duplicate-
	// name error, which is the collision guarantee CompletionRequest.Extra
	// documents.
	Extra map[string]any `json:",embed"`
}

// wireStreamOptions asks a streaming endpoint for a usage chunk at the end
// (OpenAI's `stream_options.include_usage`), so a streamed call reports
// the counts the plain call does.
type wireStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type wireChoice struct {
	Index        int32       `json:"index"`
	Message      wireMessage `json:"message"`
	FinishReason string      `json:"finish_reason"`
}

type wireUsage struct {
	PromptTokens            int32                    `json:"prompt_tokens"`
	CompletionTokens        int32                    `json:"completion_tokens"`
	TotalTokens             int32                    `json:"total_tokens"`
	PromptTokensDetails     *wirePromptTokensDetails `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *wireCompletionDetails   `json:"completion_tokens_details,omitempty"`
}

// wirePromptTokensDetails and wireCompletionDetails are the usage breakdown
// OpenAI introduced and some local servers copy; a member the server omits
// stays nil, so "not reported" survives decoding.
type wirePromptTokensDetails struct {
	CachedTokens *int32 `json:"cached_tokens,omitempty"`
}

type wireCompletionDetails struct {
	ReasoningTokens *int32 `json:"reasoning_tokens,omitempty"`
}

type wireResponse struct {
	Id      string       `json:"id"`
	Model   string       `json:"model"`
	Object  string       `json:"object"`
	Choices []wireChoice `json:"choices"`
	Usage   wireUsage    `json:"usage"`
	Timings *wireTimings `json:"timings,omitempty"`
	State   *wireState   `json:"state,omitempty"`
}

type wireErrorBlock struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

type wireErrorEnvelope struct {
	Error wireErrorBlock `json:"error"`
}

type wireModelEntry struct {
	Id string `json:"id"`
}

type wireModelsResponse struct {
	Data []wireModelEntry `json:"data"`
}

func (inst *Client) Complete(ctx context.Context, req CompletionRequest) (resp CompletionResponse, err error) {
	if err = validateRequest(req); err != nil {
		return
	}

	var body []byte
	body, err = inst.route.Encode(req)
	if err != nil {
		err = eh.Errorf("encode request: %w", err)
		return
	}

	url := inst.baseUrl + "chat/completions"

	t0 := time.Now()
	var status, attempts int
	var rawBody []byte
	if inst.observer != nil {
		defer func() {
			inst.observer(RequestStat{
				Model:        req.ModelId,
				FinishReason: resp.FinishReason,
				Status:       status,
				Attempts:     attempts,
				Elapsed:      time.Since(t0),
				InputTokens:  resp.InputTokens,
				OutputTokens: resp.OutputTokens,
				Err:          err,
			})
		}()
	}

	status, rawBody, attempts, err = inst.sendRetrying(ctx, http.MethodPost, url, contentTypeJSON, body, req.Headers)
	if err != nil {
		return
	}

	if status < 200 || status >= 300 {
		err = inst.classifyHttpError(ctx, url, status, rawBody)
		return
	}

	var wresp wireResponse
	err = json.Unmarshal(rawBody, &wresp)
	if err != nil {
		err = eb.Build().Str("rawSnippet", snippet(string(rawBody), 256)).Errorf("decode response: %w", err)
		return
	}

	if len(wresp.Choices) == 0 {
		err = eb.Build().Str("rawSnippet", snippet(string(rawBody), 256)).Errorf("openaichat: response has no choices")
		return
	}

	choice := wresp.Choices[0]
	cleanContent, thought := inst.route.reasoningOf(choice.Message.Content, choice.Message.ReasoningContent, choice.Message.Reasoning)
	resp = CompletionResponse{
		Content:      cleanContent,
		Reasoning:    thought,
		FinishReason: choice.FinishReason,
		ToolCalls:    fromWireToolCalls(choice.Message.ToolCalls),
		InputTokens:  wresp.Usage.PromptTokens,
		OutputTokens: wresp.Usage.CompletionTokens,
		Id:           wresp.Id,
		Model:        wresp.Model,
	}
	if d := wresp.Usage.PromptTokensDetails; d != nil && d.CachedTokens != nil {
		resp.CachedInputTokens = option.Some(*d.CachedTokens)
	}
	if d := wresp.Usage.CompletionTokensDetails; d != nil && d.ReasoningTokens != nil {
		resp.ReasoningTokens = option.Some(*d.ReasoningTokens)
	}
	resp.Account = serverAccount(wresp.Timings, wresp.State)

	// A truncated or content-filtered answer must not masquerade as a complete
	// one. resp stays populated so the caller can inspect the partial content.
	// tool_calls is a valid terminal state and is not flagged here.
	if isIncompleteFinishReason(resp.FinishReason) {
		err = eb.Build().
			Str("finishReason", resp.FinishReason).
			Int("outputTokens", int(resp.OutputTokens)).
			Errorf("openaichat: completion stopped early: %w", ErrIncompleteCompletion)
		return
	}
	return
}

// ListModels fetches available model IDs from the OpenAI-compatible /models
// endpoint, sorted. Useful for diagnosing a 404/400 on Complete: the caller can
// see what the server actually exposes (Complete already embeds this list in
// its error on 400/404). A non-2xx status returns an error; classifyHttpError
// calls this best-effort and ignores that error.
func (inst *Client) ListModels(ctx context.Context) (models []string, err error) {
	url := inst.baseUrl + "models"

	var status int
	var rawBody []byte
	status, rawBody, _, err = inst.sendRetrying(ctx, http.MethodGet, url, "", nil, nil)
	if err != nil {
		return
	}
	if status < 200 || status >= 300 {
		err = eb.Build().
			Str("url", url).
			Int("status", status).
			Str("rawSnippet", snippet(string(rawBody), 256)).
			Errorf("openaichat: list models returned a non-2xx status")
		return
	}

	var parsed wireModelsResponse
	err = json.Unmarshal(rawBody, &parsed)
	if err != nil {
		err = eb.Build().Str("rawSnippet", snippet(string(rawBody), 256)).Errorf("decode models: %w", err)
		return
	}

	models = make([]string, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		models = append(models, m.Id)
	}
	slices.Sort(models)
	return
}

// sendRetrying performs send() up to RetryPolicy.MaxAttempts times, backing off
// between retryable failures. It returns the last attempt's status / body and
// the number of attempts made.
func (inst *Client) sendRetrying(ctx context.Context, method, url string, contentType string, body []byte, headers map[string]string) (status int, raw []byte, attempts int, err error) {
	maxAttempts := max(inst.retry.MaxAttempts, 1)
	for attempt := 1; ; attempt++ {
		attempts = attempt
		var retryAfter time.Duration
		status, raw, retryAfter, err = inst.send(ctx, method, url, contentType, body, headers)

		if attempt >= maxAttempts || !retryable(status, err) {
			return
		}
		delay := inst.backoff(attempt, retryAfter)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			err = eb.Build().Str("url", url).Errorf("openaichat: context done during retry backoff: %w", ctx.Err())
			return
		case <-timer.C:
		}
	}
}

// send performs a single round-trip: build the request, set headers, execute,
// and read (up to maxResponseBytes) the body. contentType labels a non-nil
// body: JSON for a completion, multipart for a transcription. A non-2xx status is returned in
// status with err == nil; err is set only for transport / read failures.
// retryAfter carries the parsed Retry-After header when present.
func (inst *Client) send(ctx context.Context, method, url string, contentType string, body []byte, headers map[string]string) (status int, raw []byte, retryAfter time.Duration, err error) {
	var reqBody io.Reader
	if body != nil {
		reqBody = bytes.NewReader(body)
	}
	var httpReq *http.Request
	httpReq, err = http.NewRequestWithContext(ctx, method, url, reqBody)
	if err != nil {
		err = eh.Errorf("new request: %w: %w", errRequestBuild, err)
		return
	}
	setHeaders(httpReq, headers)
	if body != nil {
		httpReq.Header.Set("Content-Type", contentType)
	}
	httpReq.Header.Set("Accept", "application/json")
	if inst.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+inst.apiKey)
	}

	var httpResp *http.Response
	httpResp, err = inst.httpClient.Do(httpReq)
	if err != nil {
		err = eb.Build().Str("url", url).Errorf("http do: %w", err)
		return
	}
	defer func() {
		closeErr := httpResp.Body.Close()
		if closeErr != nil && err == nil {
			err = eh.Errorf("close body: %w", closeErr)
		}
	}()

	status = httpResp.StatusCode
	retryAfter = parseRetryAfter(httpResp.Header.Get("Retry-After"))

	reader := io.Reader(httpResp.Body)
	if inst.maxResponseBytes > 0 {
		reader = io.LimitReader(httpResp.Body, inst.maxResponseBytes+1)
	}
	raw, err = io.ReadAll(reader)
	if err != nil {
		err = eh.Errorf("read body: %w", err)
		return
	}
	if inst.maxResponseBytes > 0 && int64(len(raw)) > inst.maxResponseBytes {
		err = eb.Build().Str("url", url).Int("status", status).Int64("maxResponseBytes", inst.maxResponseBytes).Errorf("read body: %w", ErrResponseTooLarge)
		return
	}
	return
}

// retryable reports whether a failed attempt should be retried: a transport /
// read error (except caller-context cancellation and the deterministic
// failures a retry would repeat), or a transient HTTP status.
func retryable(status int, err error) (ok bool) {
	if err != nil {
		ok = !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) &&
			!errors.Is(err, ErrResponseTooLarge) && !errors.Is(err, errRequestBuild)
		return
	}
	switch status {
	case http.StatusTooManyRequests, // 429
		http.StatusInternalServerError, // 500
		http.StatusBadGateway,          // 502
		http.StatusServiceUnavailable,  // 503
		http.StatusGatewayTimeout:      // 504
		ok = true
	}
	return
}

// maxRetryAfter bounds any parsed Retry-After duration to prevent int64
// overflow in time.Duration multiplication or unbounded sleeps.
const maxRetryAfter = 24 * time.Hour

// backoff returns the delay before the next attempt: the provider's Retry-After
// if present, otherwise exponential growth from BaseDelay with full jitter,
// both capped at MaxDelay.
func (inst *Client) backoff(attempt int, retryAfter time.Duration) (delay time.Duration) {
	maxD := inst.retry.MaxDelay
	if retryAfter > 0 {
		if maxD > 0 && retryAfter > maxD {
			return maxD
		}
		return retryAfter
	}
	base := inst.retry.BaseDelay
	if base <= 0 {
		base = 500 * time.Millisecond
	}
	d := base
	for i := 1; i < attempt; i++ {
		if d > (1<<62)/2 {
			d = maxD
			if d <= 0 {
				d = maxRetryAfter
			}
			break
		}
		d *= 2
		if maxD > 0 && d >= maxD {
			d = maxD
			break
		}
	}
	if maxD > 0 && d > maxD {
		d = maxD
	}
	if d <= 0 {
		d = base
	}
	if d == math.MaxInt64 {
		d--
	}
	// full jitter: uniform in [0, d]
	delay = time.Duration(rand.Int64N(int64(d) + 1))
	return
}

// parseRetryAfter parses a Retry-After header value (delta-seconds or HTTP-date)
// into a non-negative duration capped at maxRetryAfter; an unparseable / past
// value yields 0.
func parseRetryAfter(v string) (d time.Duration) {
	if v == "" {
		return
	}
	if secs, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
		if secs > 0 {
			maxSecs := int64(maxRetryAfter / time.Second)
			if secs > maxSecs {
				return maxRetryAfter
			}
			d = time.Duration(secs) * time.Second
		}
		return
	}
	if t, err := http.ParseTime(v); err == nil {
		if until := time.Until(t); until > 0 {
			if until > maxRetryAfter {
				return maxRetryAfter
			}
			d = until
		}
	}
	return
}

// inlineThoughtTags are the inline reasoning delimiters some chat models emit
// in the visible content instead of (or in addition to) the OpenAI
// reasoning_content extension: DeepSeek-R1 / Qwen use <think>, and some
// Google-served Gemma variants use <thought>.
var inlineThoughtTags = [...]struct{ open, close string }{
	{"<think>", "</think>"},
	{"<thought>", "</thought>"},
}

// extractInlineThought pulls inline reasoning blocks (see inlineThoughtTags)
// out of content and concatenates them into a single reasoning string. Both
// the OpenAI reasoning_content extension and these inline tags need to feed
// CompletionResponse.Reasoning. An opening tag with no matching close is left
// in place — better to keep it visible than drop trailing content.
//
// A closing tag with no opening tag before it is the other half of the same
// convention: chat templates that open the block in the prompt (DeepSeek-R1
// distills, some Qwen 3 templates) leave the output starting inside it, so
// everything before that close is reasoning.
func extractInlineThought(content string) (clean, thought string) {
	clean = content
	for _, tag := range inlineThoughtTags {
		if head, tail, found := strings.Cut(clean, tag.close); found && !strings.Contains(head, tag.open) {
			thought = joinReasoning(thought, head)
			clean = tail
		}
		var blocks string
		clean, blocks = stripTaggedBlocks(clean, tag.open, tag.close)
		thought = joinReasoning(thought, blocks)
	}
	return
}

// stripTaggedBlocks removes every openTag…closeTag delimited block from s,
// returning the remaining text and the joined block contents. An unmatched
// open tag terminates the scan and is left in place.
func stripTaggedBlocks(s, openTag, closeTag string) (clean, blocks string) {
	clean = s
	for {
		before, afterOpen, found := strings.Cut(clean, openTag)
		if !found {
			return
		}
		inner, afterClose, found := strings.Cut(afterOpen, closeTag)
		if !found {
			return
		}
		blocks = joinReasoning(blocks, inner)
		clean = before + afterClose
	}
}

// joinReasoning concatenates two reasoning fragments with a blank line,
// dropping empties. Used to merge the reasoning_content extension with any
// inline blocks, and to merge multiple inline blocks with one another.
func joinReasoning(a, b string) (out string) {
	switch {
	case a == "":
		out = b
	case b == "":
		out = a
	default:
		out = a + "\n\n" + b
	}
	return
}

// isIncompleteFinishReason reports whether a finish_reason marks an answer that
// was truncated (token budget exhausted) or withheld (content filter) rather
// than completed normally. Unknown or empty reasons are treated as complete to
// avoid false positives across providers that omit or rename the field.
func isIncompleteFinishReason(reason string) (incomplete bool) {
	switch strings.ToLower(reason) {
	case "length", "max_tokens", "content_filter":
		incomplete = true
	}
	return
}

// EncodeRequest is the chat-completions request as the wire carries it
// under the default route: the bytes Complete posts for req. A pure
// function of req, so a harness can record what a provider would have
// received without a client.
func EncodeRequest(req CompletionRequest) (body []byte, err error) {
	return DefaultRoute().Encode(req)
}

// Encode is the request as the wire carries it under the route: the late
// system messages travel as the route declares. The bytes are the plain
// call's; a streamed call ([Client.CompleteStream]) adds the stream flags
// and is otherwise the same request.
func (inst Route) Encode(req CompletionRequest) (body []byte, err error) {
	return inst.encode(req, false)
}

func (inst Route) encode(req CompletionRequest, stream bool) (body []byte, err error) {
	wreq := wireRequest{
		Model:           req.ModelId,
		Messages:        make([]wireOutMessage, 0, len(req.Messages)),
		Temperature:     req.Temperature,
		MaxTokens:       req.MaxTokens,
		Seed:            req.Seed,
		Stop:            req.Stop,
		Stream:          stream,
		ReasoningEffort: req.ReasoningEffort,
		Extra:           req.Extra,
	}
	if stream {
		wreq.StreamOptions = &wireStreamOptions{IncludeUsage: true}
	}
	if req.NumCtx > 0 {
		wreq.Options = &wireOptions{NumCtx: req.NumCtx}
	}
	// Only send chat_template_kwargs when the caller explicitly requests
	// thinking. LM Studio's bundled Qwen 3.x template ignores
	// enable_thinking=false anyway (reasoning is always on, see package
	// doc), and Google's OpenAI-compat shim may reject unknown fields.
	// Omitting the field is the safest portable shape.
	if req.EnableThinking {
		wreq.ChatTemplateKwargs = map[string]any{"enable_thinking": true}
	}
	if req.ResponseFormat != nil {
		err = validateResponseFormat(req.ResponseFormat)
		if err != nil {
			return
		}
		wreq.ResponseFormat = toWireResponseFormat(req.ResponseFormat)
	}
	if len(req.Tools) > 0 {
		wreq.Tools = toWireTools(req.Tools)
	}
	if req.ToolChoice != "" {
		if len(req.Tools) == 0 {
			err = eh.Errorf("openaichat: ToolChoice set without Tools")
			return
		}
		wreq.ToolChoice = toWireToolChoice(req.ToolChoice)
	}
	for _, m := range inst.messagesForWire(req.Messages) {
		var wm wireOutMessage
		if wm, err = toWireMessage(m); err != nil {
			return
		}
		if inst.ReasoningReplay == ReasoningReplayAll && m.Role == ChatRoleAssistant {
			wm.ReasoningContent = &m.Reasoning
		}
		wreq.Messages = append(wreq.Messages, wm)
	}
	// Deterministic: the bytes are what an exit budget reserves, what the
	// canaries read and what an approval binds to, so the same request
	// must give the same bytes (map keys in Extra sort).
	body, err = json.Marshal(wreq, json.Deterministic(true))
	if err != nil {
		err = eh.Errorf("marshal: %w", err)
		return
	}
	return
}

// lateSystemNotePrefix marks a system message that is sent inside a user turn.
const lateSystemNotePrefix = "System note:\n"

// foldLateSystemMessages returns the messages as the wire carries them: the
// leading system messages joined into one, and every later system message
// moved into the next user turn as a marked note (several in a row join in
// order), or sent as a user turn of its own when no user turn follows before
// another role does. msgs is not modified.
func foldLateSystemMessages(msgs []Message) (out []Message) {
	lead := 0
	for lead < len(msgs) && msgs[lead].Role == ChatRoleSystem {
		lead++
	}
	late := false
	for _, m := range msgs[lead:] {
		if m.Role == ChatRoleSystem {
			late = true
			break
		}
	}
	if lead <= 1 && !late {
		out = msgs
		return
	}
	out = make([]Message, 0, len(msgs))
	if lead > 0 {
		parts := make([]string, 0, lead)
		for _, m := range msgs[:lead] {
			parts = append(parts, m.Content)
		}
		out = append(out, Message{Role: ChatRoleSystem, Content: strings.Join(parts, "\n\n")})
	}
	var pending []string
	flush := func() {
		if len(pending) > 0 {
			out = append(out, Message{Role: ChatRoleUser, Content: strings.Join(pending, "\n\n")})
			pending = nil
		}
	}
	for _, m := range msgs[lead:] {
		switch {
		case m.Role == ChatRoleSystem:
			pending = append(pending, lateSystemNotePrefix+m.Content)
		case m.Role == ChatRoleUser && len(pending) > 0:
			m.Content = strings.Join(append(pending, m.Content), "\n\n")
			pending = nil
			out = append(out, m)
		default:
			flush()
			out = append(out, m)
		}
	}
	flush()
	return
}

func validateResponseFormat(rf *ResponseFormat) (err error) {
	switch rf.Type {
	case "json_object":
	case "json_schema":
		if rf.Name == "" || len(rf.Schema) == 0 {
			err = eh.Errorf("openaichat: json_schema response format requires Name and Schema")
		}
	default:
		err = eb.Build().Str("type", rf.Type).Errorf("openaichat: unknown ResponseFormat.Type")
	}
	return
}

func toWireMessage(m Message) (wm wireOutMessage, err error) {
	wm = wireOutMessage{
		Role:       m.Role.String(),
		Content:    m.Content,
		ToolCallId: m.ToolCallId,
	}
	if len(m.Images) > 0 {
		parts := make([]any, 0, 1+len(m.Images))
		if m.Content != "" {
			parts = append(parts, wireTextPart{Type: "text", Text: m.Content})
		}
		for i, img := range m.Images {
			if !strings.HasPrefix(img.MediaType, "image/") || len(img.Data) == 0 {
				err = eb.Build().Int("image", i).Str("mediaType", img.MediaType).
					Errorf("openaichat: an image needs an image/* media type and data")
				return
			}
			parts = append(parts, wireImagePart{Type: "image_url", ImageUrl: wireImageUrl{
				Url: "data:" + img.MediaType + ";base64," + base64.StdEncoding.EncodeToString(img.Data),
			}})
		}
		wm.Content = parts
	}
	if len(m.ToolCalls) > 0 {
		wm.ToolCalls = make([]wireToolCall, 0, len(m.ToolCalls))
		for _, tc := range m.ToolCalls {
			wm.ToolCalls = append(wm.ToolCalls, wireToolCall{
				Id:           tc.Id,
				Type:         "function",
				Function:     wireToolCallFunction{Name: tc.Name, Arguments: wireArguments(tc.Arguments)},
				ExtraContent: toWireExtraContent(tc.ExtraContent),
			})
		}
	}
	return
}

// wireArguments is a call's arguments as they are echoed back: the empty
// object where the model sent none. The member is a JSON document in a
// string, which the empty string is not, and a chat template that parses
// it may read the empty string as an argument of its own (ADR-0426
// (proposed) §SD6).
func wireArguments(args string) string {
	if strings.TrimSpace(args) == "" {
		return "{}"
	}
	return args
}

// toWireExtraContent is a call's extra content as it is echoed back, nil,
// which leaves the member out, where the call has none.
func toWireExtraContent(extra string) (v jsontext.Value) {
	if extra != "" {
		v = jsontext.Value(extra)
	}
	return
}

// fromWireExtraContent is the member as [ToolCall] keeps it: an absent
// member and a null one are both no extra content.
func fromWireExtraContent(v jsontext.Value) (extra string) {
	if len(v) == 0 || v.Kind() == jsontext.KindNull {
		return
	}
	extra = string(v)
	return
}

func toWireTools(tools []Tool) (out []wireTool) {
	out = make([]wireTool, 0, len(tools))
	for _, t := range tools {
		out = append(out, wireTool{
			Type:     "function",
			Function: wireToolFunction(t),
		})
	}
	return
}

// toWireToolChoice maps the overloaded ToolChoice string: the keywords pass
// through as a bare string, anything else is treated as a function name to
// force ({"type":"function","function":{"name":…}}).
func toWireToolChoice(choice string) (out any) {
	switch choice {
	case "auto", "none", "required":
		out = choice
	default:
		out = map[string]any{
			"type":     "function",
			"function": map[string]any{"name": choice},
		}
	}
	return
}

func toWireResponseFormat(rf *ResponseFormat) (w *wireResponseFormat) {
	w = &wireResponseFormat{Type: rf.Type}
	if rf.Type == "json_schema" {
		w.JSONSchema = &wireJSONSchema{Name: rf.Name, Schema: rf.Schema, Strict: rf.Strict}
	}
	return
}

func fromWireToolCalls(wtc []wireToolCall) (out []ToolCall) {
	if len(wtc) == 0 {
		return
	}
	out = make([]ToolCall, 0, len(wtc))
	for _, w := range wtc {
		out = append(out, ToolCall{Id: w.Id, Name: w.Function.Name, Arguments: w.Function.Arguments, ExtraContent: fromWireExtraContent(w.ExtraContent)})
	}
	return
}

func sentinelForStatus(status int) (sentinel error) {
	switch {
	case status == http.StatusTooManyRequests:
		sentinel = ErrRateLimited
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		sentinel = ErrAuth
	case status == http.StatusPaymentRequired:
		sentinel = ErrPaymentRequired
	case status == http.StatusNotFound:
		sentinel = ErrModelNotFound
	case status >= 500:
		sentinel = ErrServer
	default:
		sentinel = ErrBadRequest // 400 / 422 and other 4xx
	}
	return
}

func (inst *Client) classifyHttpError(ctx context.Context, url string, status int, rawBody []byte) (err error) {
	sentinel := sentinelForStatus(status)
	var env wireErrorEnvelope
	// Best-effort: error responses are usually JSON, but truncated /
	// non-JSON bodies should not mask the HTTP status. On a 404, or a 400
	// that names the model, we additionally probe /models so callers see
	// what is actually exposed — typical cause is a typo'd ModelId. Other
	// 400s (context too long, a malformed tool schema) are about the
	// request, and a probe would only add a round-trip to them.
	unmarshalErr := json.Unmarshal(rawBody, &env)
	bld := eb.Build().
		Str("url", url).
		Int("status", status)
	if status == http.StatusNotFound || (status == http.StatusBadRequest && namesUnknownModel(string(rawBody))) {
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		models, listErr := inst.ListModels(pctx)
		cancel()
		if listErr == nil && len(models) > 0 {
			bld = bld.Strs("availableModels", models)
		}
	}
	if unmarshalErr != nil {
		err = bld.
			Str("rawSnippet", snippet(string(rawBody), 256)).
			Errorf("openaichat: non-2xx response: %w", &HTTPError{Status: status, Message: snippet(string(rawBody), 160), sentinel: sentinel})
		return
	}
	err = bld.
		Str("apiErrorType", env.Error.Type).
		Str("apiErrorMessage", env.Error.Message).
		Errorf("openaichat: non-2xx response with an API error: %w", &HTTPError{Status: status, Message: env.Error.Message, sentinel: sentinel})
	return
}

// HTTPError is a provider's non-2xx answer: the status and the message it
// gave, in the error's text so that it survives a trip as a string. It
// unwraps to the sentinel for the status.
type HTTPError struct {
	Status   int
	Message  string
	sentinel error
}

func (inst *HTTPError) Error() (s string) {
	s = "HTTP " + strconv.Itoa(inst.Status)
	if inst.Message != "" {
		s += ": " + inst.Message
	}
	return
}

func (inst *HTTPError) Unwrap() (err error) { return inst.sentinel }

// namesUnknownModel says an error body reads as a model that is not
// there — "model 'x' not found", "unknown model", "does not exist" — rather
// than as a problem with the request that merely mentions the model
// ("This model's maximum context length is …").
func namesUnknownModel(body string) (yes bool) {
	b := strings.ToLower(body)
	if !strings.Contains(b, "model") {
		return false
	}
	for _, phrase := range [...]string{"not found", "does not exist", "unknown model", "invalid model", "no such model", "not available"} {
		if strings.Contains(b, phrase) {
			return true
		}
	}
	return false
}

// Close releases the idle connections of the client's own transport; an
// injected one (WithHTTPClient) is the caller's to close.
func (inst *Client) Close() (err error) {
	if inst.ownsHTTPClient {
		inst.httpClient.CloseIdleConnections()
	}
	return
}

// snippet trims s to at most n bytes — cut back to a UTF-8 rune boundary — for
// embedding in error payloads without overwhelming logs or emitting invalid
// UTF-8.
func snippet(s string, n int) (out string) {
	if len(s) <= n {
		out = s
		return
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	out = s[:cut] + "…"
	return
}

// setHeaders sets a request's caller-supplied headers. It runs before the
// client sets its own, so those win.
func setHeaders(httpReq *http.Request, headers map[string]string) {
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}
}
