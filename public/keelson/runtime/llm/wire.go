package llm

import (
	"time"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/llm/openaichat"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
)

// The wire forms, encoded through buscodec as plain CBOR structs with a
// version byte — the chlocalbroker shape rather than a generated leeway
// codec, because a completion request is a nested message model (tool
// definitions carry JSON schemas, tool calls nest in messages) that a
// flat facts row would flatten into a dozen parallel columns for no
// reader's benefit. The record that IS a flat row is the call fact
// (introspect.go), and that one is a table.

const wireVersion uint8 = 2

// wireRequest is the envelope on runtime.llm.complete: the caller's purpose and
// sensitivity declaration, and the completion request minus what the
// service owns (the model id, the endpoint).
type wireRequest struct {
	V           uint8  `json:"v"`
	Purpose     string `json:"purpose,omitempty"`
	Sensitivity uint8  `json:"sensitivity,omitempty"`
	// Tier is the content's TLP tier (ADR-0312 §SD2); 0 is CLEAR.
	Tier uint8 `json:"tier,omitempty"`
	// Profile and Route are the caller's harness profile and route ids
	// (ADR-0310 §SD4); Approval the journal key of an approved exit
	// (ADR-0312 §SD3).
	Profile  string `json:"profile,omitempty"`
	Route    string `json:"route,omitempty"`
	Approval string `json:"approval,omitempty"`

	Messages       []openaichat.Message       `json:"messages"`
	Temperature    *float32                   `json:"temperature,omitempty"`
	MaxTokens      int32                      `json:"max_tokens,omitempty"`
	Seed           *int64                     `json:"seed,omitempty"`
	Stop           []string                   `json:"stop,omitempty"`
	EnableThinking bool                       `json:"enable_thinking,omitempty"`
	Tools          []openaichat.Tool          `json:"tools,omitempty"`
	ToolChoice     string                     `json:"tool_choice,omitempty"`
	ResponseFormat *openaichat.ResponseFormat `json:"response_format,omitempty"`
	// Extra is the request's provider-specific members as one JSON object,
	// so a nested member keeps its shape across the bus codec.
	Extra []byte `json:"extra,omitempty"`
	// DeadlineUnixNanos carries the caller's ctx deadline, since the
	// handler has no ctx of its own. 0 means none.
	DeadlineUnixNanos int64 `json:"deadline_ns,omitempty"`
	// Conversation, Turn and Round say what the call belongs to, and
	// ParentCallId which call it continues (ADR-0264 §SD2); recorded on
	// either subject (ADR-0277 §SD5). Round counts from 0 and is read only
	// beside a Turn.
	Conversation string `json:"conversation,omitempty"`
	Turn         string `json:"turn,omitempty"`
	Round        uint32 `json:"round,omitempty"`
	ParentCallId string `json:"parent_call_id,omitempty"`
	// SideCall names a call of the conversation that does not continue
	// its messages (Request.SideCall).
	SideCall string `json:"side_call,omitempty"`
	// Final says the call's name is not used again (Request.Final).
	Final bool `json:"final,omitempty"`
	// Run is the caller's journal run (ADR-0325 §SD5).
	Run uint64 `json:"run,omitempty"`
	// Journal is the key of the request entry written before the call
	// (ADR-0357 §SD1).
	Journal string `json:"journal,omitempty"`
	// OmitFrom and OmitTo declare the range of the logical conversation
	// the request left out (ADR-0264 §SD3); OmitTo 0 is none.
	OmitFrom uint32 `json:"omit_from,omitempty"`
	OmitTo   uint32 `json:"omit_to,omitempty"`
	// CancelKey is the requester's handle for runtime.llm.cancel; empty is a
	// request that cannot be stopped early.
	CancelKey string `json:"cancel_key,omitempty"`
	// StreamInbox, when set, is the requester's private inbox
	// (app.BusInboxI) the service publishes the answer's deltas to while
	// the provider writes it (ADR-0286 §SD2); the reply is unchanged.
	StreamInbox string `json:"stream_inbox,omitempty"`
	// OnBehalfTask, OnBehalfEpoch and OnBehalfCall name the agent task
	// whose work this completion is, and the dispatcher's call that caused
	// it (ADR-0269 §SD6); empty for the app's own.
	OnBehalfTask  string `json:"obo_task,omitempty"`
	OnBehalfEpoch uint64 `json:"obo_epoch,omitempty"`
	OnBehalfCall  string `json:"obo_call,omitempty"`
}

// wireCancel is the message on runtime.llm.cancel: stop the sender's completion
// that carried Key. No reply.
type wireCancel struct {
	V   uint8  `json:"v"`
	Key string `json:"key"`
}

// wireRelease is the message on runtime.llm.release: the sender has
// finished with Names and what is below them. No reply.
type wireRelease struct {
	V     uint8    `json:"v"`
	Names []string `json:"names"`
}

// wireStatesRequest is the request on runtime.llm.states; Conversation is
// the asker's own, which the count leaves out with what is below it.
type wireStatesRequest struct {
	V            uint8  `json:"v"`
	Conversation string `json:"conversation,omitempty"`
}

// wireLaneStates is one lane of a states reply (LaneStates).
type wireLaneStates struct {
	Lane   string `json:"lane"`
	States int32  `json:"states,omitempty"`
	Source string `json:"source,omitempty"`
	Wanted int32  `json:"wanted,omitempty"`
}

// wireStatesReply is the reply on runtime.llm.states.
type wireStatesReply struct {
	Ok     bool             `json:"ok"`
	Reason string           `json:"reason,omitempty"`
	Lanes  []wireLaneStates `json:"lanes,omitempty"`
}

func wireOfLaneStates(ls []LaneStates) (out []wireLaneStates) {
	for _, l := range ls {
		out = append(out, wireLaneStates{Lane: l.Lane, States: l.States, Source: l.Source, Wanted: int32(l.Wanted)})
	}
	return
}

// wireDescribe is the reply on runtime.llm.describe.
type wireDescribe struct {
	V            uint8  `json:"v"`
	Configured   bool   `json:"configured"`
	Model        string `json:"model,omitempty"`
	EndpointHost string `json:"endpoint_host,omitempty"`
	Local        bool   `json:"local,omitempty"`
	Trusted      bool   `json:"trusted,omitempty"`
	MaxTokens    int32  `json:"max_tokens,omitempty"`
	// ContextTokens is the model's context size, 0 unknown; ContextSource
	// says where it came from.
	ContextTokens int32  `json:"context_tokens,omitempty"`
	ContextSource string `json:"context_source,omitempty"`
	Reason        string `json:"reason,omitempty"`
	// TimeoutNs is the service's bound on one completion
	// (BOXER_LLM_TIMEOUT), the wait a client takes when it names none.
	TimeoutNs int64 `json:"timeout_ns,omitempty"`
	// The transcription route (ADR-0383 §SD2).
	TranscribeConfigured   bool   `json:"transcribe_configured,omitempty"`
	TranscribeModel        string `json:"transcribe_model,omitempty"`
	TranscribeDiarizeModel string `json:"transcribe_diarize_model,omitempty"`
	TranscribeEndpointHost string `json:"transcribe_endpoint_host,omitempty"`
	TranscribeLocal        bool   `json:"transcribe_local,omitempty"`
	TranscribeTrusted      bool   `json:"transcribe_trusted,omitempty"`
	TranscribeMaxBytes     int64  `json:"transcribe_max_bytes,omitempty"`
	TranscribeTimeoutNs    int64  `json:"transcribe_timeout_ns,omitempty"`
	TranscribeReason       string `json:"transcribe_reason,omitempty"`
	// Lanes are the lanes (ADR-0410 §SD5); the fields above are the near
	// lane's.
	Lanes []wireLane `json:"lanes,omitempty"`
}

// wireLane is one lane in runtime.llm.describe.
type wireLane struct {
	Id            string `json:"id"`
	Configured    bool   `json:"configured,omitempty"`
	Model         string `json:"model,omitempty"`
	EndpointHost  string `json:"endpoint_host,omitempty"`
	Local         bool   `json:"local,omitempty"`
	Trusted       bool   `json:"trusted,omitempty"`
	MaxTokens     int32  `json:"max_tokens,omitempty"`
	ContextTokens int32  `json:"context_tokens,omitempty"`
	ContextSource string `json:"context_source,omitempty"`
	TimeoutNs     int64  `json:"timeout_ns,omitempty"`
	Streams       int32  `json:"streams,omitempty"`
	States        int32  `json:"states,omitempty"`
	StatesSource  string `json:"states_source,omitempty"`
	SessionHeader string `json:"session_header,omitempty"`
	// SummaryReasoningTokens is absent from a lane that is sent no
	// reasoning budget.
	SummaryReasoningTokens int32  `json:"summary_reasoning_tokens,omitempty"`
	Reason                 string `json:"reason,omitempty"`
	// Health is absent from a service that measures none.
	Health *wireHealth `json:"health,omitempty"`
	// Admits and AdmitsConfined are AdmissionE by tier, absent from a
	// service that does not say.
	Admits         []int `json:"admits,omitempty"`
	AdmitsConfined []int `json:"admits_confined,omitempty"`
}

func wireOfLanes(ls []LaneDescription) (out []wireLane) {
	for _, l := range ls {
		out = append(out, wireLane{Id: l.Id, Configured: l.Configured, Model: l.Model, EndpointHost: l.EndpointHost, Local: l.Local,
			Trusted: l.Trusted, MaxTokens: l.MaxTokens, ContextTokens: l.ContextTokens, ContextSource: l.ContextSource,
			TimeoutNs: int64(l.Timeout), Streams: l.Streams, States: l.States, StatesSource: l.StatesSource, SessionHeader: l.SessionHeader, SummaryReasoningTokens: l.SummaryReasoningTokens, Reason: l.Reason, Health: wireOfHealth(l.Health),
			Admits: wireOfAdmissions(l.Admits.Ordinary), AdmitsConfined: wireOfAdmissions(l.Admits.Confined)})
	}
	return
}

func lanesOfWire(ws []wireLane) (out []LaneDescription) {
	for _, w := range ws {
		out = append(out, LaneDescription{Id: w.Id, Configured: w.Configured, Model: w.Model, EndpointHost: w.EndpointHost, Local: w.Local,
			Trusted: w.Trusted, MaxTokens: w.MaxTokens, ContextTokens: w.ContextTokens, ContextSource: w.ContextSource,
			Timeout: time.Duration(w.TimeoutNs), Streams: w.Streams, States: w.States, StatesSource: w.StatesSource, SessionHeader: w.SessionHeader, SummaryReasoningTokens: w.SummaryReasoningTokens, Reason: w.Reason, Health: healthOfWire(w.Health),
			Admits: LaneAdmissions{Ordinary: admissionsOfWire(w.Admits), Confined: admissionsOfWire(w.AdmitsConfined)}})
	}
	return
}

// wireDelta is one coalesced advance of a streamed answer, published to
// the request's StreamInbox (ADR-0286 §SD2). The offsets are where the new
// text starts in the answer and the reasoning so far, in bytes, so a gap
// is visible to the reader; Tools are the names of the tool calls that
// began since the last delta. Advisory: the reply is the answer, and no
// terminal delta exists.
type wireDelta struct {
	V               uint8    `json:"v"`
	CallKey         string   `json:"call_key,omitempty"`
	Seq             uint32   `json:"seq"`
	ContentOffset   uint32   `json:"content_offset,omitempty"`
	Content         string   `json:"content,omitempty"`
	ReasoningOffset uint32   `json:"reasoning_offset,omitempty"`
	Reasoning       string   `json:"reasoning,omitempty"`
	Tools           []string `json:"tools,omitempty"`
	// Segments are the finished segments of a diarized transcription
	// (ADR-0383 §SD6); a reader that does not know them reads the text.
	Segments []wireSegment `json:"segments,omitempty"`
}

// wireReply is the reply on runtime.llm.complete. Ok false carries the reason and
// the kind of failure, so a caller can map it back onto the client's
// sentinel errors; a truncated completion is Ok with Incomplete set and
// its content kept, the client's own contract.
type wireReply struct {
	V            uint8                 `json:"v"`
	Ok           bool                  `json:"ok"`
	Reason       string                `json:"reason,omitempty"`
	ErrorKind    string                `json:"error_kind,omitempty"`
	Content      string                `json:"content,omitempty"`
	Reasoning    string                `json:"reasoning,omitempty"`
	FinishReason string                `json:"finish_reason,omitempty"`
	ToolCalls    []openaichat.ToolCall `json:"tool_calls,omitempty"`
	InputTokens  int32                 `json:"input_tokens,omitempty"`
	OutputTokens int32                 `json:"output_tokens,omitempty"`
	Incomplete   bool                  `json:"incomplete,omitempty"`
	ElapsedNs    int64                 `json:"elapsed_ns,omitempty"`
	// CallId is the call's identity, what a retained turn's successor
	// names as its parent.
	CallId string `json:"call_id,omitempty"`
	// Retention and RetentionReason are the verdict on a retained request
	// (ADR-0264 §SD4).
	Retention       uint8  `json:"retention,omitempty"`
	RetentionReason string `json:"retention_reason,omitempty"`
	// CachedInputTokens and ReasoningTokens are nil when the provider did
	// not report them (ADR-0300 §SD2).
	CachedInputTokens *int32 `json:"cached_input_tokens,omitempty"`
	ReasoningTokens   *int32 `json:"reasoning_tokens,omitempty"`
	// Account is the server's own account of the call, nil when it said
	// nothing (ADR-0420 §SD5).
	Account *wireAccount `json:"account,omitempty"`
	// RereadTokens and ChangedTokens are the service's own count of what
	// the call read again (Response.RereadTokens); absent where it could
	// not be told.
	RereadTokens  *int64 `json:"reread_tokens,omitempty"`
	ChangedTokens *int64 `json:"changed_tokens,omitempty"`
	// Admission, Rule, Refusal and RetryAfterNs are how the metering rules
	// decided the call (ADR-0300 §SD5); QueuedNs how long it waited and
	// Remaining what each rule on its accounts leaves.
	Admission    string          `json:"admission,omitempty"`
	Rule         string          `json:"rule,omitempty"`
	Refusal      string          `json:"refusal,omitempty"`
	RetryAfterNs int64           `json:"retry_after_ns,omitempty"`
	QueuedNs     int64           `json:"queued_ns,omitempty"`
	Remaining    []wireRemaining `json:"remaining,omitempty"`
	// ApprovalPath, Sink and Tier say a refusal is an exit above the
	// route's clearance that the named path may approve (ADR-0312 §SD3);
	// Digest is the content digest of the request bytes the route
	// refused, for the approval entry to record what was approved.
	ApprovalPath string `json:"approval_path,omitempty"`
	Sink         string `json:"sink,omitempty"`
	Tier         string `json:"tier_name,omitempty"`
	Digest       string `json:"digest,omitempty"`
}

// The failure kinds a reply can name, mapped back onto openaichat's
// sentinels by the client.
const (
	errKindRefused       = "refused"
	errKindAuth          = "auth"
	errKindModelNotFound = "model_not_found"
	errKindRateLimited   = "rate_limited"
	errKindPayment       = "payment_required"
	errKindBadRequest    = "bad_request"
	errKindServer        = "server"
	errKindTimeout       = "timeout"
	errKindCancelled     = "cancelled"
	// errKindIncomplete is an answer the provider ended early — the token
	// ceiling, a content filter — with no text to hand over.
	errKindIncomplete = "incomplete"
	errKindOther      = "other"
)

func encode[T any](v T) (b []byte, err error) {
	b, err = buscodec.Encode(v)
	if err != nil {
		err = eh.Errorf("llm: encode: %w", err)
	}
	return
}

func decode[T any](b []byte) (v T, err error) {
	v, err = buscodec.Decode[T](b)
	if err != nil {
		err = eh.Errorf("llm: decode: %w", err)
	}
	return
}

// wireAccount is a server's account of a call on the bus: every member a
// pointer, so what the server did not say stays unsaid.
type wireAccount struct {
	Served        *string `json:"served,omitempty"`
	Source        *string `json:"source,omitempty"`
	Place         *string `json:"place,omitempty"`
	EvictedTokens *int32  `json:"evicted_tokens,omitempty"`
	QueueMs       *int64  `json:"queue_ms,omitempty"`
	ReadTokens    *int32  `json:"read_tokens,omitempty"`
	ReadMs        *int64  `json:"read_ms,omitempty"`
	AnswerTokens  *int32  `json:"answer_tokens,omitempty"`
	AnswerMs      *int64  `json:"answer_ms,omitempty"`
	CacheTokens   *int32  `json:"cache_tokens,omitempty"`
}

func ptrOf[T any](o option.Option[T]) *T {
	if !o.Has {
		return nil
	}
	return &o.Val
}

func optOf[T any](p *T) (o option.Option[T]) {
	if p != nil {
		o = option.Some(*p)
	}
	return
}

// wireOfAccount is a's wire form, nil for an account that says nothing.
func wireOfAccount(a openaichat.ServerAccount) *wireAccount {
	if a.IsZero() {
		return nil
	}
	return &wireAccount{
		Served: ptrOf(a.Served), Source: ptrOf(a.Source), Place: ptrOf(a.Place),
		EvictedTokens: ptrOf(a.EvictedTokens), QueueMs: ptrOf(a.QueueMs),
		ReadTokens: ptrOf(a.ReadTokens), ReadMs: ptrOf(a.ReadMs),
		AnswerTokens: ptrOf(a.AnswerTokens), AnswerMs: ptrOf(a.AnswerMs), CacheTokens: ptrOf(a.CacheTokens),
	}
}

func accountOfWire(w *wireAccount) (a openaichat.ServerAccount) {
	if w == nil {
		return
	}
	return openaichat.ServerAccount{
		Served: optOf(w.Served), Source: optOf(w.Source), Place: optOf(w.Place),
		EvictedTokens: optOf(w.EvictedTokens), QueueMs: optOf(w.QueueMs),
		ReadTokens: optOf(w.ReadTokens), ReadMs: optOf(w.ReadMs),
		AnswerTokens: optOf(w.AnswerTokens), AnswerMs: optOf(w.AnswerMs), CacheTokens: optOf(w.CacheTokens),
	}
}
