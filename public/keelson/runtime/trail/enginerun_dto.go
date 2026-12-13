package trail

import "github.com/stergiotis/boxer/public/functional/option"

// EngineRun is one line of an inference server's request log that starts
// or stops a run of the server (ADR-0421 (proposed) §SD3). The row's time
// is the line's. File and Offset say where the line was read: File is the
// identity of the log file, a fingerprint of its beginning, and Offset the
// byte the line starts at; the pair names the line, and a line stored
// twice is the same row twice.
type EngineRun struct {
	_ struct{} `kind:"engineRun"`

	Id uint64 `lw:",id"`
	// Kind's value is the label; its membership id is what a query filters on.
	Kind   string `lw:"runtimeKindEngineRun,symbol"`
	File   string `lw:"engineRunFile,symbol"`
	Offset uint64 `lw:"engineRunOffset,u64Array,unit"`
	// Event is "start" or "stop". A run without a stop line still runs or
	// ended without a clean shutdown; the next start line in the same file
	// tells which.
	Event string                `lw:"engineRunEvent,symbol"`
	Pid   option.Option[uint64] `lw:"engineRunPid,u64Array,unit"`
	// Model, Backend, ContextTokens and Slots are what a start line says
	// the run serves: the model, what computes it, the longest prompt and
	// how many conversations' states it holds at once.
	Model         option.Option[string] `lw:"engineRunModel,symbol"`
	Backend       option.Option[string] `lw:"engineRunBackend,symbol"`
	ContextTokens option.Option[uint64] `lw:"engineRunContext,u64Array,unit"`
	Slots         option.Option[uint32] `lw:"engineRunSlots,u32Array,unit"`
	// Line is the line as written, so a member not lifted out stays
	// readable.
	Line string `lw:"engineRunLine,textArray,unit"`
}
