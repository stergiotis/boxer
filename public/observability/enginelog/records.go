package enginelog

import (
	"time"

	"github.com/stergiotis/boxer/public/functional/option"
)

// Run is what a `start` line says of the run it opens, and for a `stop`
// line the process that ended. A member the line does not carry is absent.
type Run struct {
	Pid     option.Option[int64]
	Model   option.Option[string]
	Family  option.Option[string]
	Backend option.Option[string]
	// Ctx is the longest prompt the run takes, in tokens, and Slots how
	// many conversations' states it holds at once.
	Ctx   option.Option[int64]
	Slots option.Option[int64]
}

// Request is one `request` line of the request log. Members the server
// leaves out for stages a request never reached are absent here as well,
// never zero.
type Request struct {
	Id      option.Option[string]
	Method  option.Option[string]
	Path    option.Option[string]
	Ua      option.Option[string]
	Status  option.Option[int64]
	Outcome option.Option[string]
	Error   option.Option[string]

	Model       option.Option[string]
	Stream      option.Option[bool]
	Tools       option.Option[bool]
	Think       option.Option[string]
	ThinkBudget option.Option[int64]
	Images      option.Option[int64]
	MaxTokens   option.Option[int64]
	Temperature option.Option[float64]
	TopP        option.Option[float64]
	TopK        option.Option[int64]
	MinP        option.Option[float64]

	// Session, Turn and Step are the label the expert log carries too.
	Session option.Option[string]
	Turn    option.Option[int64]
	Step    option.Option[int64]

	PromptTokens  option.Option[int64]
	Slot          option.Option[int64]
	LiveTokens    option.Option[int64]
	CommonTokens  option.Option[int64]
	SlotSession   option.Option[string]
	SlotRoute     option.Option[string]
	EvictedTokens option.Option[int64]
	CachedTokens  option.Option[int64]
	CacheSource   option.Option[string]
	CacheMiss     option.Option[string]

	CompletionTokens option.Option[int64]
	ThinkTokens      option.Option[int64]
	DecodeSteps      option.Option[int64]
	ToolCalls        option.Option[int64]
	Finish           option.Option[string]

	ParseMs   option.Option[float64]
	QueueMs   option.Option[float64]
	PrefillMs option.Option[float64]
	TtftMs    option.Option[float64]
	DecodeMs  option.Option[float64]
	PostMs    option.Option[float64]
	TotalMs   option.Option[float64]

	PrefillTps option.Option[float64]
	DecodeTps  option.Option[float64]
}

// PhaseE names what a phase's routed rows were for. The expert log writes
// the four below; a phase name this package does not know is kept as
// written.
type PhaseE string

const (
	PhasePrefill PhaseE = "prefill"
	PhaseDecode  PhaseE = "decode"
	PhaseVerify  PhaseE = "verify"
	PhaseDraft   PhaseE = "draft"
)

// AllPhases is the order the expert log writes its phases in.
var AllPhases = []PhaseE{PhasePrefill, PhaseDecode, PhaseVerify, PhaseDraft}

// UseKindE says whose choice a use records.
type UseKindE string

const (
	// UseKindUses is the router's choice: the line's `uses` member.
	UseKindUses UseKindE = "uses"
	// UseKindRan is the experts that ran where the engine rerouted rows
	// after the router: the line's `ran` member.
	UseKindRan UseKindE = "ran"
)

// Use is one expert at one routing site in one phase: how often the phase
// chose it and the sum of the gate weights it was chosen with.
type Use struct {
	Site       uint32
	Expert     uint32
	Selections uint64
	Weight     float64
}

// PhaseUses are the uses of one phase, in the order the line lists them.
type PhaseUses struct {
	Phase PhaseE
	// Rows is the line's `rows` member for the phase, absent when the line
	// does not name the phase there.
	Rows option.Option[uint64]
	Uses []Use
}

// ExpertLine is one line of the expert log.
type ExpertLine struct {
	Offset int64
	// Time is when the server wrote the line, to the second.
	Time  time.Time
	Model string
	// Session is absent when the request named no conversation; Turn and
	// Step are -1 for a request without a message list.
	Session option.Option[string]
	Turn    int64
	Step    int64
	Sites   uint32
	Experts uint32
	K       uint32
	// Uses holds one entry per phase the `uses` member names, the known
	// phases first in AllPhases order. Ran is nil when the line has no
	// `ran` member.
	Uses []PhaseUses
	Ran  []PhaseUses
}
