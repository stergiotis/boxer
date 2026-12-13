package trail

import "github.com/stergiotis/boxer/public/functional/option"

// EngineRequest is one request line of an inference server's request log
// (ADR-0421 (proposed) §SD3): what the server says it did for one HTTP
// request, written when the request ended. The row's time is the line's.
// A member the server left out, as it does for a stage the request never
// reached, is absent here, never zero. File and Offset are as on
// [EngineRun].
//
// ResponseId is the id the server answered with, which the host keeps as
// [LlmCall].ProviderId: the two rows of one completion join on it.
type EngineRequest struct {
	_ struct{} `kind:"engineRequest"`

	Id uint64 `lw:",id"`
	// Kind's value is the label; its membership id is what a query filters on.
	Kind       string                `lw:"runtimeKindEngineRequest,symbol"`
	File       string                `lw:"engineRequestFile,symbol"`
	Offset     uint64                `lw:"engineRequestOffset,u64Array,unit"`
	ResponseId option.Option[string] `lw:"engineRequestResponseId,stringArray,unit"`
	// Session is the name the request gave its conversation, and Turn and
	// Step the server's count of where in it the request stands.
	Session option.Option[string] `lw:"engineRequestSession,stringArray,unit"`
	Turn    option.Option[uint32] `lw:"engineRequestTurn,u32Array,unit"`
	Step    option.Option[uint32] `lw:"engineRequestStep,u32Array,unit"`
	// Status is the HTTP status, Outcome how the request ended in the
	// server's word, and Finish why the model stopped.
	Status  option.Option[uint32] `lw:"engineRequestStatus,u32Array,unit"`
	Outcome option.Option[string] `lw:"engineRequestOutcome,symbol"`
	Finish  option.Option[string] `lw:"engineRequestFinish,symbol"`
	Model   option.Option[string] `lw:"engineRequestModel,symbol"`
	// CachedTokens are the prompt tokens the server did not read again and
	// CacheSource where it took them from.
	PromptTokens     option.Option[uint32] `lw:"engineRequestPromptTokens,u32Array,unit"`
	CachedTokens     option.Option[uint32] `lw:"engineRequestCachedTokens,u32Array,unit"`
	CacheSource      option.Option[string] `lw:"engineRequestCacheSource,symbol"`
	CompletionTokens option.Option[uint32] `lw:"engineRequestCompletionTokens,u32Array,unit"`
	// Slot is the place in the server the request ran in, SlotRoute why it
	// got that one, and EvictedTokens the tokens of another conversation's
	// state given up for it.
	Slot          option.Option[uint32] `lw:"engineRequestSlot,u32Array,unit"`
	SlotRoute     option.Option[string] `lw:"engineRequestSlotRoute,symbol"`
	EvictedTokens option.Option[uint32] `lw:"engineRequestEvictedTokens,u32Array,unit"`
	// The stages, in milliseconds: waiting for a place, reading the
	// prompt, answering, and the whole request.
	QueueMs   option.Option[float64] `lw:"engineRequestQueueMs,f64Array,unit"`
	PrefillMs option.Option[float64] `lw:"engineRequestPrefillMs,f64Array,unit"`
	DecodeMs  option.Option[float64] `lw:"engineRequestDecodeMs,f64Array,unit"`
	TotalMs   option.Option[float64] `lw:"engineRequestTotalMs,f64Array,unit"`
	// Line is the line as written, so a member not lifted out stays
	// readable.
	Line string `lw:"engineRequestLine,textArray,unit"`
}
