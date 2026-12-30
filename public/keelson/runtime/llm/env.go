package llm

import "github.com/stergiotis/boxer/public/config/env"

// The ADR-0009 env registry entries: the host's one provider (ADR-0254
// §SD2), lifted from mdedit's `BOXER_MDEDIT_LLM_*` (ADR-0216 §SD3) and
// renamed. Neither the endpoint nor the model has a default: a wrong
// default model is worse than a refusal, and the service refuses with the
// reason when either is unset.
var (
	// Endpoint is the OpenAI-compatible base URL. Unset means no model:
	// `runtime.llm.describe` says so and `runtime.llm.complete` refuses.
	Endpoint = env.NewString(env.Spec{
		Name:        "BOXER_LLM_ENDPOINT",
		Description: "OpenAI-compatible chat-completions base URL the host's llm service talks to (e.g. http://localhost:1234/v1); unset means no model is offered to apps",
		Category:    env.CategoryLLM,
	})

	// Model has no default on purpose; the endpoint knows its own models.
	Model = env.NewString(env.Spec{
		Name:        "BOXER_LLM_MODEL",
		Description: "model id the host's llm service completes with; unset means no model is offered even with the endpoint set",
		Category:    env.CategoryLLM,
	})

	// ApiKey is its own variable rather than a fallback chain over
	// provider-specific names: a sensitive value has exactly one name per
	// consumer. Empty is valid — local endpoints take no key.
	ApiKey = env.NewString(env.Spec{
		Name:        "BOXER_LLM_APIKEY",
		Description: "API key the host's llm service sends to the endpoint; empty for local endpoints that take none",
		Category:    env.CategoryLLM,
		Sensitive:   true,
	})

	// MaxTokens must cover reasoning AND answer on models that think inline.
	MaxTokens = env.NewInt(env.Spec{
		Name:        "BOXER_LLM_MAXTOKENS",
		Default:     "4096",
		Description: "completion token ceiling per runtime.llm.complete when the request names none",
		Category:    env.CategoryLLM,
	})

	// ReasoningEffort is the one reasoning level the host asks of its model,
	// sent as the OpenAI chat-completions member reasoning_effort. Unset
	// sends nothing and leaves the provider's default; the values are
	// OpenAI's, and a model or compatible server may accept only some of
	// them, or reject the member outright.
	ReasoningEffort = env.NewCategorialString(env.Spec{
		Name:        "BOXER_LLM_REASONING_EFFORT",
		Description: "reasoning level sent as reasoning_effort on every runtime.llm.complete whose request does not set one in its provider-specific extra; unset sends none and leaves the provider's default; each model accepts only some of the values, and a server that does not know the member may reject the call; reasoning tokens count against BOXER_LLM_MAXTOKENS",
		Category:    env.CategoryLLM,
	}, []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"})

	// ReasoningReplay says whether the near lane sends a reply's reasoning
	// back with the assistant message on later requests (ADR-0426
	// (proposed) §SD2). Which of it the model then reads is its chat
	// template's.
	ReasoningReplay = env.NewCategorialString(env.Spec{
		Name:        "BOXER_LLM_REASONING_REPLAY",
		Default:     ReasoningReplayAll,
		Description: "whether an assistant message goes back to the near lane's model with the reasoning its reply came with, as the message member reasoning_content: all sends it on every assistant message, empty for a reply without reasoning; none leaves the member out, for a server that rejects it",
		Category:    env.CategoryLLM,
	}, []string{ReasoningReplayAll, ReasoningReplayNone})

	// SummaryReasoning is the near lane's reasoning allowance for a
	// summary (ADR-0316, its update of 2026-12-28).
	SummaryReasoning = env.NewInt(env.Spec{
		Name:        "BOXER_LLM_SUMMARY_REASONING_TOKENS",
		Default:     "0",
		Description: "for a near-lane model that reasons before it answers: how many tokens it may reason when a chat asks it to summarise a conversation, added to the summary's own output ceiling and sent as the request member reasoning_budget_tokens, at which the server ends the reasoning and has the model answer; a chat takes at most an eighth of the lane's context, and less where a summary's request leaves less room; the longer call must still end within the lane's timeout; 0 adds nothing and sends no member, for a model that does not reason or a server that rejects the member",
		Category:    env.CategoryLLM,
	})

	// Timeout bounds one completion on the service side. A client that
	// names no wait of its own learns it from runtime.llm.describe and waits that
	// long plus ReplyMargin, so this one value governs the apps too.
	Timeout = env.NewDuration(env.Spec{
		Name:        "BOXER_LLM_TIMEOUT",
		Default:     "120s",
		Description: "wall-clock bound on one runtime.llm.complete; the service cancels the provider call at it, and app clients that name no timeout of their own wait that long plus a few seconds for the reply",
		Category:    env.CategoryLLM,
	})

	// TrustedHosts are endpoint hosts the deployment declares under its own
	// control: the sensitivity wall (ADR-0254 §SD3) treats them as it treats
	// loopback, so confined content may reach them.
	TrustedHosts = env.NewString(env.Spec{
		Name:        "BOXER_LLM_TRUSTED_HOSTS",
		Description: "comma-separated endpoint host names or IPs, without port, that the llm service treats like loopback: confined (sealed) content may be sent to them; list only machines under your own control, and prefer an https endpoint",
		Category:    env.CategoryLLM,
	})

	// ContextTokens is the model's context size as the deployment states
	// it; unset, the service asks the endpoint's model list once.
	ContextTokens = env.NewInt(env.Spec{
		Name:        "BOXER_LLM_CONTEXT_TOKENS",
		Default:     "0",
		Description: "the model's context size in tokens, reported by runtime.llm.describe so a chat can say how full its conversation is; 0 asks the endpoint's model list once at start (context_length, max_model_len and the like), and a server that reports none leaves it unknown",
		Category:    env.CategoryLLM,
	})

	// Streams is how many calls the near lane carries at once (ADR-0410
	// (proposed) §SD12): a local engine that decodes one stream says 1.
	Streams = env.NewInt(env.Spec{
		Name:        "BOXER_LLM_STREAMS",
		Default:     "0",
		Description: "how many model calls the near lane carries at once; a call past it waits in the service's queue, inside its own time limit, and a chat starts no more sub-runs on the lane than it has streams; 0 sets no limit",
		Category:    env.CategoryLLM,
	})

	// States is how many conversations' states the near lane's server
	// keeps at once (ADR-0420 (proposed) §SD1).
	States = env.NewInt(env.Spec{
		Name:        "BOXER_LLM_STATES",
		Default:     "0",
		Description: "how many conversations' states the near lane's server keeps at once, for a server that keeps what it has read of a conversation under the conversation's name; a chat then starts fewer sub-runs beside a conversation on the lane than the lane has states, so the conversation's own state is not given up for them; 0 takes the number the server names on its model list, and limits nothing where it names none",
		Category:    env.CategoryLLM,
	})

	// SessionHeader names the header a completion on the near lane names
	// its conversation with (ADR-0420 (proposed) §SD7).
	SessionHeader = env.NewString(env.Spec{
		Name:        "BOXER_LLM_SESSION_HEADER",
		Default:     DefaultSessionHeader,
		Description: "name of the request header a completion on the near lane names its conversation with, for a server that keeps state per name; sent only to loopback and to BOXER_LLM_TRUSTED_HOSTS; set it to the name the server reads, or to none to send no name",
		Category:    env.CategoryLLM,
	})

	// SessionPrefix is the host's own first segment of every name it sends
	// (ADR-0420 (proposed) §SD2).
	SessionPrefix = env.NewString(env.Spec{
		Name:        "BOXER_LLM_SESSION_PREFIX",
		Description: "a label for this host, put before every conversation name it sends to a server that keeps state per name (label/conversation), so that several hosts sharing one server keep their names apart; it names a host, not a person, and records keep the conversation's id without it; unset sends the conversation's name alone",
		Category:    env.CategoryLLM,
	})

	// The far lane (ADR-0410 (proposed) §SD2): a copy of the near lane's
	// variables above, each with its own default equal to its near
	// counterpart's. None inherits the value its near variable is set to:
	// a far lane with no key of its own sends none.
	FarEndpoint = env.NewString(env.Spec{
		Name:        "BOXER_LLM_FAR_ENDPOINT",
		Description: "OpenAI-compatible chat-completions base URL of the far lane (ADR-0410); unset, with BOXER_LLM_FAR_MODEL, means the host has the near lane alone",
		Category:    env.CategoryLLM,
	})
	FarModel = env.NewString(env.Spec{
		Name:        "BOXER_LLM_FAR_MODEL",
		Description: "model id the far lane completes with; unset means the far lane is not configured even with its endpoint set",
		Category:    env.CategoryLLM,
	})
	FarApiKey = env.NewString(env.Spec{
		Name:        "BOXER_LLM_FAR_APIKEY",
		Description: "API key the far lane sends to its endpoint; empty sends none, and the near lane's key is never sent there",
		Category:    env.CategoryLLM,
		Sensitive:   true,
	})
	FarMaxTokens = env.NewInt(env.Spec{
		Name:        "BOXER_LLM_FAR_MAXTOKENS",
		Default:     "4096",
		Description: "completion token ceiling of a far-lane call whose request names none",
		Category:    env.CategoryLLM,
	})
	FarReasoningEffort = env.NewCategorialString(env.Spec{
		Name:        "BOXER_LLM_FAR_REASONING_EFFORT",
		Description: "reasoning level sent as reasoning_effort on every far-lane call whose request does not set one in its provider-specific extra; unset sends none",
		Category:    env.CategoryLLM,
	}, []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"})
	FarReasoningReplay = env.NewCategorialString(env.Spec{
		Name:        "BOXER_LLM_FAR_REASONING_REPLAY",
		Default:     ReasoningReplayAll,
		Description: "whether an assistant message goes back to the far lane's model with the reasoning its reply came with, as the message member reasoning_content: all or none, as BOXER_LLM_REASONING_REPLAY",
		Category:    env.CategoryLLM,
	}, []string{ReasoningReplayAll, ReasoningReplayNone})
	FarSummaryReasoning = env.NewInt(env.Spec{
		Name:        "BOXER_LLM_FAR_SUMMARY_REASONING_TOKENS",
		Default:     "0",
		Description: "how many tokens the far lane's model may reason when a chat asks it to summarise a conversation, as BOXER_LLM_SUMMARY_REASONING_TOKENS; 0 adds nothing and sends no member",
		Category:    env.CategoryLLM,
	})
	FarTimeout = env.NewDuration(env.Spec{
		Name:        "BOXER_LLM_FAR_TIMEOUT",
		Default:     "120s",
		Description: "wall-clock bound on one far-lane completion; clients that name no timeout of their own wait that long plus a few seconds",
		Category:    env.CategoryLLM,
	})
	FarContextTokens = env.NewInt(env.Spec{
		Name:        "BOXER_LLM_FAR_CONTEXT_TOKENS",
		Default:     "0",
		Description: "the far lane's model context size in tokens; 0 asks the far endpoint's model list once at start",
		Category:    env.CategoryLLM,
	})
	FarStates = env.NewInt(env.Spec{
		Name:        "BOXER_LLM_FAR_STATES",
		Default:     "0",
		Description: "how many conversations' states the far lane's server keeps at once; a chat then starts fewer sub-runs beside a conversation on the lane than the lane has states; 0 takes the number the server names on its model list, and limits nothing where it names none",
		Category:    env.CategoryLLM,
	})
	FarStreams = env.NewInt(env.Spec{
		Name:        "BOXER_LLM_FAR_STREAMS",
		Default:     "0",
		Description: "how many model calls the far lane carries at once; a call past it waits in the service's queue, inside its own time limit, and a chat starts no more sub-runs on the lane than it has streams; 0 sets no limit",
		Category:    env.CategoryLLM,
	})

	FarSessionHeader = env.NewString(env.Spec{
		Name:        "BOXER_LLM_FAR_SESSION_HEADER",
		Default:     DefaultSessionHeader,
		Description: "name of the request header a completion on the far lane names its conversation with; sent only to loopback and to BOXER_LLM_TRUSTED_HOSTS; none sends no name",
		Category:    env.CategoryLLM,
	})

	// Retain is the deployment's ceiling on keeping message text (ADR-0264
	// §SD1, replacing ADR-0254's BOXER_LLM_KEEP_MESSAGES): off keeps sizes
	// and counts only; ring keeps prompt and completion text on this
	// process's keelson('llm_calls') rows for every call; durable does that
	// and also keeps the messages of retained requests on boxer.facts.
	Retain = env.NewCategorialString(env.Spec{
		Name:        "BOXER_LLM_RETAIN",
		Default:     string(RetainOff),
		Description: "ceiling on keeping model message text: off (sizes and counts only), ring (text on this process's keelson('llm_calls') rows), durable (ring, plus the messages of runtime.llm.retain.* requests on boxer.facts, kept until removed by hand)",
		Category:    env.CategoryLLM,
	}, []string{string(RetainOff), string(RetainRing), string(RetainDurable)})

	// Moderators are the apps that may write the metering rules (ADR-0300
	// §SD7). The bus checks the capability an app declares; the service
	// checks this list as well, so a manifest alone does not make a
	// moderator.
	Moderators = env.NewString(env.Spec{
		Name:        "BOXER_LLM_MODERATORS",
		Description: "comma-separated app ids that may set, list and cancel through runtime.llm.ration.* (ADR-0300): the moderators that throttle and refuse model calls; empty means no app may",
		Category:    env.CategoryLLM,
	})

	// Unruled decides calls when the ledger could not be rebuilt from the
	// trail at start (ADR-0300 §SD5): allow keeps serving with counts that
	// start from zero, refuse holds every call until the host restarts.
	Unruled = env.NewCategorialString(env.Spec{
		Name:        "BOXER_LLM_RATION_UNRULED",
		Default:     string(UnruledAllow),
		Description: "what the llm service does when its usage ledger could not be rebuilt from boxer.facts at start: allow (serve, counting from zero) or refuse (refuse every model call until restart)",
		Category:    env.CategoryLLM,
	}, []string{string(UnruledAllow), string(UnruledRefuse)})
)

// UnruledE is a BOXER_LLM_RATION_UNRULED value.
type UnruledE string

const (
	UnruledAllow  UnruledE = "allow"
	UnruledRefuse UnruledE = "refuse"
)

// RetainE is a BOXER_LLM_RETAIN level, ordered: each keeps what the one
// before it does.
type RetainE string

const (
	RetainOff     RetainE = "off"
	RetainRing    RetainE = "ring"
	RetainDurable RetainE = "durable"
)

// atLeast says level keeps what other keeps.
func (inst RetainE) atLeast(other RetainE) (yes bool) {
	return inst.rank() >= other.rank()
}

func (inst RetainE) rank() (r int) {
	switch inst {
	case RetainRing:
		return 1
	case RetainDurable:
		return 2
	default:
		return 0
	}
}
