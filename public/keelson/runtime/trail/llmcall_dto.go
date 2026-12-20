package trail

import "github.com/stergiotis/boxer/public/functional/option"

// LlmCall is one completion the model service answered, refused or failed
// (ADR-0254 §SD4): why it was asked, what it cost, how it ended — and
// nothing of what was said. Who asked is the row's [Origin]; the
// conversation and the task, when there are any, its [Conversation] and
// [Delegation]. The row's timestamp is when the request reached the service.
type LlmCall struct {
	_ struct{} `kind:"llmCall"`

	Id uint64 `lw:",id"`
	// Kind's value is the label; its membership id is what a query filters on.
	Kind string `lw:"runtimeKindLlmCall,symbol"`
	// CallId is the service-minted id of the call, the row's natural key.
	// Parent is the call this one continues (ADR-0264 §SD2).
	CallId string                `lw:"llmCallId,stringArray,unit"`
	Parent option.Option[string] `lw:"llmCallParent,stringArray,unit"`
	// Purpose is book/slug, what keelson('llm_prompts') joins on.
	Purpose string `lw:"llmCallPurpose,symbol"`
	// Sensitivity is "ordinary" or "confined" (ADR-0145 §SD3).
	Sensitivity string `lw:"llmCallSensitivity,symbol"`
	// Model and EndpointHost are the host's configuration at the time of the
	// call; ReportedModel is the name the provider answered with and
	// ProviderId its id for the completion, the key into its own records.
	Model         string                `lw:"llmCallModel,symbol"`
	EndpointHost  string                `lw:"llmCallEndpointHost,symbol"`
	ReportedModel option.Option[string] `lw:"llmCallReportedModel,symbol"`
	ProviderId    option.Option[string] `lw:"llmCallProviderId,stringArray,unit"`
	// The request's shape. ToolsDigest is the digest of the tool definitions
	// offered, absent when none were; MaxTokens the ceiling asked for.
	Messages    uint32                `lw:"llmCallMessages,u32Array,unit"`
	Tools       uint32                `lw:"llmCallTools,u32Array,unit"`
	ToolsDigest option.Option[string] `lw:"llmCallToolsDigest,stringArray,unit"`
	MaxTokens   uint32                `lw:"llmCallMaxTokens,u32Array,unit"`
	// The answer's cost.
	PromptBytes     uint64 `lw:"llmCallPromptBytes,u64Array,unit"`
	CompletionBytes uint64 `lw:"llmCallCompletionBytes,u64Array,unit"`
	InputTokens     uint32 `lw:"llmCallInputTokens,u32Array,unit"`
	OutputTokens    uint32 `lw:"llmCallOutputTokens,u32Array,unit"`
	ToolCalls       uint32 `lw:"llmCallToolCalls,u32Array,unit"`
	FinishReason    string `lw:"llmCallFinishReason,symbol"`
	ElapsedMs       uint64 `lw:"llmCallElapsedMs,u64Array,unit"`
	// How it ended: truncated at the ceiling, refused by the service, or
	// the provider's error text — one element when there is one. A
	// truncated call that had nothing to hand over is Incomplete and
	// carries an Error: it failed.
	Incomplete bool     `lw:"llmCallIncomplete,bool"`
	Refused    bool     `lw:"llmCallRefused,bool"`
	Error      []string `lw:"llmCallError,stringArray"`
	// Retention is the verdict on keeping the text (ADR-0264 §SD4):
	// "not-asked", "kept" or "not-kept".
	Retention string `lw:"llmCallRetention,symbol"`
	// MessagesFrom is the ordinal the call's own LlmMessage rows start at:
	// 0 when it wrote the whole request, the parent's length when it wrote
	// only what was new. HistoryHash is the hash over the logical
	// conversation after the call. OmitFrom and OmitTo are the range of the
	// logical conversation the request declared it left out.
	MessagesFrom uint32                `lw:"llmCallRetainedFrom,u32Array,unit"`
	HistoryHash  string                `lw:"llmCallHistoryHash,stringArray,unit"`
	OmitFrom     option.Option[uint32] `lw:"llmCallOmitFrom,u32Array,unit"`
	OmitTo       option.Option[uint32] `lw:"llmCallOmitTo,u32Array,unit"`
	// CachedInputTokens and ReasoningTokens are the parts of InputTokens
	// and OutputTokens the provider reports as served from its prompt cache
	// and spent reasoning; absent when it reports none (ADR-0300 §SD2).
	CachedInputTokens option.Option[uint32] `lw:"llmCallCachedInputTokens,u32Array,unit"`
	ReasoningTokens   option.Option[uint32] `lw:"llmCallReasoningTokens,u32Array,unit"`
	// Admission is how the metering rules decided the call (ADR-0300
	// §SD5): "admitted", "clamped", "queued" or "refused"; AdmissionRule
	// the rule that decided it when one did, and QueuedMs how long the call
	// waited for a slot. Absent on a call refused before admission ran.
	Admission     option.Option[string] `lw:"llmCallAdmission,symbol"`
	AdmissionRule option.Option[string] `lw:"llmCallAdmissionRule,symbol"`
	QueuedMs      option.Option[uint64] `lw:"llmCallQueuedMs,u64Array,unit"`
	// Profile and Route are the harness profile and route the call ran
	// under (ADR-0310 §SD4), absent for a caller that declared none. Tier
	// is the content's TLP tier as the wall saw it (ADR-0312 §SD2), and
	// Approval the tagged id of the journal's approval entry an exit above
	// the route's clearance went under (§SD3; ADR-0325 §SD5), a reference
	// to that entry and what laws L14 and L33 join on.
	Profile      option.Option[string] `lw:"llmCallProfile,symbol"`
	Route        option.Option[string] `lw:"llmCallRoute,symbol"`
	Tier         uint32                `lw:"llmCallTier,u32Array,unit"`
	Approval     option.Option[uint64] `lw:"llmCallApproval,foreignKey"`
	RequestEntry option.Option[uint64] `lw:"llmCallRequestEntry,foreignKey"`
	// Verb is the call's verb, "complete" or "transcribe" (ADR-0383 §SD5);
	// absent on rows written before transcription existed, which are
	// completions. A transcription's row carries its audio's media type,
	// the digest of its bytes and its length in milliseconds as the answer
	// reported it, and on a diarized request how many speakers the answer
	// labelled. PromptBytes is the multipart body that left.
	Verb           option.Option[string] `lw:"llmCallVerb,symbol"`
	AudioMediaType option.Option[string] `lw:"llmCallAudioMediaType,symbol"`
	AudioDigest    option.Option[string] `lw:"llmCallAudioDigest,stringArray,unit"`
	AudioMs        option.Option[uint64] `lw:"llmCallAudioMs,u64Array,unit"`
	Speakers       option.Option[uint32] `lw:"llmCallSpeakers,u32Array,unit"`
	// The server's own account of the call (ADR-0420 (proposed) §SD5),
	// each absent when the server reported none. Served is what became of
	// the conversation's state: "held", "restored", or "read" when the
	// prompt was read again; StateSource where reused tokens came from and
	// Place why the call got the place in the server it got, both in the
	// server's words. EvictedTokens are tokens of another state given up
	// for the call and ServerQueueMs how long it waited for its place,
	// which QueuedMs, the host's own admission wait, does not include.
	// ReadTokens are the prompt tokens the server read and ReadMs the time
	// that took; AnswerMs is the time it took to answer.
	Served        option.Option[string] `lw:"llmCallServed,symbol"`
	StateSource   option.Option[string] `lw:"llmCallStateSource,symbol"`
	Place         option.Option[string] `lw:"llmCallPlace,symbol"`
	EvictedTokens option.Option[uint32] `lw:"llmCallEvictedTokens,u32Array,unit"`
	ServerQueueMs option.Option[uint64] `lw:"llmCallServerQueueMs,u64Array,unit"`
	ReadTokens    option.Option[uint32] `lw:"llmCallReadTokens,u32Array,unit"`
	ReadMs        option.Option[uint64] `lw:"llmCallReadMs,u64Array,unit"`
	AnswerMs      option.Option[uint64] `lw:"llmCallAnswerMs,u64Array,unit"`
	// RereadTokens and ChangedTokens are the model service's own count of
	// the prompt tokens the server had read for the conversation before
	// and read again for this call: the first where the request continued
	// the previous one, the second where it did not, as after a compaction
	// (ADR-0420 (proposed) §SD5). Absent for a conversation's first call
	// and for a server that reports no cached tokens.
	RereadTokens  option.Option[uint64] `lw:"llmCallRereadTokens,u64Array,unit"`
	ChangedTokens option.Option[uint64] `lw:"llmCallChangedTokens,u64Array,unit"`
}
