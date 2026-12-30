package chat

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
	"lukechampine.com/blake3"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun/projection"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/headstore"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence/anchor"
)

// The harness profile (ADR-0310 §SD7 and §SD11): what the harness made
// data — the tool registry, the prompt book, the seams' elements by name,
// the route, the round range, the compaction constants and the host's
// other limits — as one value a run can be pinned to and compared by.
// Exactly one profile is registered: the compile-date constants with the
// limits the BOXER_CHAT_* variables resolve to; the selector variable is
// wired and has one choice. The id and fingerprint go on the run row and
// on every call row the run makes (ADR-0310 §SD7), and
// keelson('harness_profiles') lists the values.
//
// A limit is the profile's and the chat reads it from the profile, so a
// changed limit changes the fingerprint. A starting value — the rounds,
// the Pixels level, the operation tools, what a new window offers — is
// only where a conversation's own setting begins: it stays a BOXER_CHAT_*
// seed, outside the profile, and the setting itself is fixed on the run
// row (journalSettings). A profile carries no authority (no grant, ceiling
// or consent class): that stays compiled in the dispatcher.

// ProfileT is one harness profile.
type ProfileT struct {
	// Id names the profile; it is not part of the fingerprint, so two
	// names for one set of values fingerprint alike.
	Id string
	// PromptBook is the prompt book's id; Tools the registry's tool names
	// in the order the model sees them.
	PromptBook string
	Tools      []string
	// Seams are the driver's seams by the names of their elements, in the
	// order they run (chat_seams.go).
	Inject    []string
	Configure []string
	Recover   []string
	ToolMode  string
	Stop      []string
	// LaneRule and ChatletLaneRule are the lane rules (ADR-0410 §SD7) the
	// plain chat and chatlets choose a model call's lane by when nothing
	// pins one: harness lane-rule ids, limits resolved from
	// BOXER_CHAT_LANE_RULE and BOXER_CHATLET_LANE_RULE. Each enters the
	// fingerprint only when it is not the near rule, so the default profile
	// keeps the fingerprint its runs were pinned to.
	LaneRule        string
	ChatletLaneRule string
	// RoundsMin and RoundsMax are the range the person picks a turn's
	// rounds from.
	RoundsMin int
	RoundsMax int
	// PixelsMax is the highest Pixels level a chat may use and
	// PixelsLocalRequired makes Only to a local model the host's rule.
	PixelsMax           string
	PixelsLocalRequired bool
	// ImageBudgetBytes, ImageBudgetCount and ImageMaxPixels bound the
	// artefact's screenshots.
	ImageBudgetBytes int64
	ImageBudgetCount int64
	ImageMaxPixels   int64
	// Compact is the compaction constants (ADR-0316); its trigger is
	// CompactTriggerPercent of the route's context, counted as the next
	// paragraph says, and the thrash check runs against
	// CompactContextFloor, the smallest context the profile is meant for. CompactTargetPercent is the share of the context a
	// compaction aims to leave the request at (projection.Constants.
	// TargetTokens): the distance to the trigger is the room one
	// compaction buys, since each costs a provider's cached prefix.
	//
	// The trigger's share is counted over what the request's fixed part,
	// the system text and the tool declarations, leaves of the context
	// (projection.Trigger), and the raise that gives over the share of
	// the whole context stops CompactReserveTokens short of the
	// context's end.
	Compact               projection.Constants
	CompactTriggerPercent int
	CompactTargetPercent  int
	CompactContextFloor   int64
	CompactReserveTokens  int64
	// SupersededReads are the reads of current state, by operation or tool
	// name, whose earlier answers a later identical call replaces in the
	// projection; SupersedeBatchBytes is how much a batch of those edits
	// must free before it is written, since each costs a provider's cached
	// prefix. Zero writes none.
	SupersededReads     []string
	SupersedeBatchBytes int
	// CallWait bounds how long a tool call waits for its call to settle
	// when it does not wait on the person; an Async call still running then
	// is pending (ADR-0358 §SD3). PendingMax bounds how long a pending call
	// is followed, and WakesMax how many turns completions may start since
	// the person last spoke (§SD4, §SD5).
	CallWait   time.Duration
	PendingMax time.Duration
	WakesMax   int
	// ElapsedStep is the step of a turn's working time at which the model
	// is told how long the turn has taken (chat_elapsed.go); zero tells it
	// nothing. It enters the fingerprint only when set, so a host that
	// leaves it off keeps every fingerprint it has.
	ElapsedStep time.Duration
	// Clock offers the model the tool read_clock (chat_clock.go) and
	// starts each turn with a note of the time.
	Clock bool
	// TurnBudget is the working time a turn is told it may take
	// (chat_elapsed.go); zero tells it of none. It tells and stops
	// nothing, and like the two above enters the fingerprint only when set.
	TurnBudget time.Duration
	// RoundsStep is the step in rounds at which the model is told how many
	// of the turn's rounds are used and left (chat_elapsed.go); zero tells
	// it nothing as it works. Like the three above it enters the
	// fingerprint only when set.
	RoundsStep int
	// CutRetries is how many calls in a row a turn asks again after the
	// provider cut one at its output ceiling before it held an answer or a
	// tool call (chat_cut.go); zero stops the turn at the first. It enters
	// the fingerprint only when set.
	CutRetries int
	// The sub-run limits (ADR-0412 §SD5): running at once per conversation,
	// and started in all, rounds and tokens per sub-run, the brief's and the result's bytes, and
	// the depth, which is one. They and the subrun tool enter a run's
	// fingerprint only when the conversation has sub-runs on, so a host that
	// never turns them on keeps every fingerprint it has; two profiles that
	// differ in them alone share a profile fingerprint.
	SubrunsMax        int
	SubrunsTotalMax   int
	SubrunRoundsMax   int
	SubrunTokensMax   int64
	SubrunBriefBytes  int
	SubrunResultBytes int
	SubrunDepth       int
	// AnchorCadence is when the run's chain heads are shipped to the
	// anchor store (ADR-0314 §SD3). It shapes the record, not what the
	// model reads, so it is outside the fingerprint.
	AnchorCadence anchor.Cadence
	// MaxDirectTools bounds how many app-declared direct operations a
	// conversation exposes as top-level tools. Zero defaults to
	// maxDirectTools (8) and does not alter the default profile's fingerprint.
	MaxDirectTools int
}

// maxDirectTools returns the profile's direct-tool cap, defaulting to
// maxDirectTools when unset.
func (inst ProfileT) maxDirectTools() int {
	if inst.MaxDirectTools > 0 {
		return inst.MaxDirectTools
	}
	return maxDirectTools
}

// Validate checks the profile against what this build registers: every
// tool and seam element named exists in its declared order, the slot is
// filled, the prompt book is the chat's, and the round range is one.
func (inst ProfileT) Validate() (err error) {
	if inst.Id == "" {
		return eb.Build().Errorf("a profile has no id")
	}
	if inst.PromptBook != promptBookId {
		return eb.Build().Str("book", inst.PromptBook).Errorf("the prompt book is not registered")
	}
	registered := make([]string, 0, len(coordinatorTools))
	for i := range coordinatorTools {
		registered = append(registered, coordinatorTools[i].name)
	}
	if strings.Join(inst.Tools, ",") != strings.Join(registered, ",") {
		return eb.Build().Str("profile", strings.Join(inst.Tools, ",")).Str("registry", strings.Join(registered, ",")).Errorf("the tools are not the registry's")
	}
	s := turnSeamsNow()
	for _, seam := range []struct {
		name  string
		named []string
		built []string
	}{
		{"inject", inst.Inject, s.inject.Names()},
		{"configure", inst.Configure, s.configure.Names()},
		{"recover", inst.Recover, s.recover.Names()},
		{"stop", inst.Stop, s.stop.Names()},
	} {
		if strings.Join(seam.named, ",") != strings.Join(seam.built, ",") {
			return eb.Build().Str("seam", seam.name).Str("profile", strings.Join(seam.named, ",")).Str("built", strings.Join(seam.built, ",")).Errorf("the seam's elements are not the build's")
		}
	}
	if _, ok := toolModeByName(inst.ToolMode); !ok {
		return eb.Build().Str("profile", inst.ToolMode).Str("built", strings.Join(toolModeNames(), ",")).Errorf("the tool mode is not the build's")
	}
	if inst.RoundsMin < 2 || inst.RoundsMax < inst.RoundsMin {
		return eb.Build().Int("min", inst.RoundsMin).Int("max", inst.RoundsMax).Errorf("the rounds are not a range")
	}
	switch inst.PixelsMax {
	case "none", "ask", "ask-once", "captures":
	default:
		return eb.Build().Str("pixels", inst.PixelsMax).Errorf("no such Pixels level")
	}
	if inst.CallWait <= 0 || inst.PendingMax <= 0 || inst.WakesMax < 0 {
		return eb.Build().Str("call_wait", inst.CallWait.String()).Str("pending_max", inst.PendingMax.String()).Int("wakes_max", inst.WakesMax).Errorf("the call limits are out of range")
	}
	if inst.ElapsedStep < 0 || (inst.ElapsedStep > 0 && inst.ElapsedStep < time.Second) {
		return eb.Build().Str("elapsed_step", inst.ElapsedStep.String()).Errorf("the elapsed step is zero or at least a second")
	}
	if inst.TurnBudget < 0 || (inst.TurnBudget > 0 && inst.TurnBudget < time.Second) {
		return eb.Build().Str("turn_budget", inst.TurnBudget.String()).Errorf("the turn budget is zero or at least a second")
	}
	if inst.RoundsStep < 0 {
		return eb.Build().Int("rounds_step", inst.RoundsStep).Errorf("the rounds step is zero or more")
	}
	if inst.CutRetries < 0 {
		return eb.Build().Int("cut_retries", inst.CutRetries).Errorf("the cut retries are zero or more")
	}
	if inst.MaxDirectTools < 0 {
		return eb.Build().Int("max_direct_tools", inst.MaxDirectTools).Errorf("max_direct_tools is zero or more")
	}
	if inst.SubrunDepth != 1 || inst.SubrunsMax < 1 || inst.SubrunsTotalMax < inst.SubrunsMax || inst.SubrunRoundsMax < 2 || inst.SubrunTokensMax <= 0 || inst.SubrunBriefBytes <= 0 || inst.SubrunResultBytes <= 0 {
		return eb.Build().Int("depth", inst.SubrunDepth).Int("max", inst.SubrunsMax).Errorf("the sub-run limits are out of range; the depth is one until a record takes another")
	}
	if inst.CompactTriggerPercent < 1 || inst.CompactTriggerPercent > 100 || inst.CompactContextFloor <= 0 {
		return eb.Build().Int("percent", inst.CompactTriggerPercent).Int64("floor", inst.CompactContextFloor).Errorf("the compaction trigger is not a share of a context")
	}
	if inst.CompactReserveTokens < 0 {
		return eb.Build().Int64("reserve", inst.CompactReserveTokens).Errorf("the compaction reserve is zero or more tokens")
	}
	if inst.CompactTargetPercent < 1 || inst.CompactTargetPercent > inst.CompactTriggerPercent {
		return eb.Build().Int("target", inst.CompactTargetPercent).Int("trigger", inst.CompactTriggerPercent).Errorf("the compaction target is a share of the context at or under the trigger")
	}
	return inst.validateHead(0)
}

// validateHead checks that compaction has room under the profile's smallest
// context for the head at its largest, every section on, with extra bytes
// more.
func (inst ProfileT) validateHead(extra int) (err error) {
	c := inst.Compact
	c.TriggerTokens = inst.CompactContextFloor * int64(inst.CompactTriggerPercent) / 100
	c.TargetTokens = inst.CompactContextFloor * int64(inst.CompactTargetPercent) / 100
	if err = c.Validate(int64(len(systemPromptOf(true, true, true))+extra) / 4); err != nil {
		return eb.Build().Errorf("compaction: %w", err)
	}
	return
}

// runFingerprint is what a run is pinned to and a resume compares
// (ADR-0308 §SD5): the profile's fingerprint and the tier the host's
// declaration maps confined content to. The tier is the part of the
// declaration the journal's labels were computed under; the rest — the
// clearances, the approvals, the canaries — the host's services enforce at
// every exit as they stand, so a change there needs no strand. The call
// rows and the profile entry carry the profile's own fingerprint, which
// keelson('harness_profiles') joins on.
func runFingerprint(profile string, confined agentrun.TierE, preset string) string {
	h := blake3.New(32, nil)
	parts := []string{"profile", profile, "confined", confined.String()}
	// A run of the plain chat fingerprints as it always has.
	if preset != "" {
		parts = append(parts, "preset", preset)
	}
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ProseDigest is the digest of the host's prompt book prose and tool
// descriptions. It is recorded for audit and informational resume notices
// without stranding existing runs when wording is refined (ADR-0308/ADR-0310 Update).
func (inst ProfileT) ProseDigest() string {
	return promptFingerprint()
}

// Fingerprint is the structural resume-compatibility digest of the profile's
// values, seam topology, and tool parameter schemas; the id and prompt/tool
// prose are outside it so wording improvements never strand saved runs
// (ADR-0308/ADR-0310 Update).
func (inst ProfileT) Fingerprint() string {
	h := blake3.New(32, nil)
	w := func(parts ...string) {
		for _, p := range parts {
			_, _ = h.Write([]byte(p))
			_, _ = h.Write([]byte{0})
		}
	}
	w("prompt_book", inst.PromptBook)
	// Per-run opt-in tools (subrun, clock, textRead) are folded in only
	// when enabled for the profile or run; each tool contributes its name
	// and parameter JSON schema, never its prose description.
	toolParts := make([]string, 0, 1+2*len(inst.Tools))
	toolParts = append(toolParts, "tools")
	for _, name := range inst.Tools {
		spec := lookupTool(name)
		if name == "subrun" || name == clockToolName || (spec != nil && spec.group == toolGroupTextRead) {
			continue
		}
		toolParts = append(toolParts, name)
		if spec != nil {
			toolParts = append(toolParts, string(spec.params))
		}
	}
	w(toolParts...)
	w(append([]string{"inject"}, inst.Inject...)...)
	w(append([]string{"configure"}, inst.Configure...)...)
	w(append([]string{"recover"}, inst.Recover...)...)
	w("toolmode", inst.ToolMode)
	w(append([]string{"stop"}, inst.Stop...)...)
	w("route", "")
	w("rounds", strconv.Itoa(inst.RoundsMin), strconv.Itoa(inst.RoundsMax))
	w("pixels", inst.PixelsMax, strconv.FormatBool(inst.PixelsLocalRequired))
	w("images", strconv.FormatInt(inst.ImageBudgetBytes, 10), strconv.FormatInt(inst.ImageBudgetCount, 10), strconv.FormatInt(inst.ImageMaxPixels, 10))
	w("async", inst.CallWait.String(), inst.PendingMax.String(), strconv.Itoa(inst.WakesMax))
	c := inst.Compact
	w("compact", strconv.Itoa(inst.CompactTriggerPercent), strconv.FormatInt(inst.CompactContextFloor, 10), strconv.Itoa(c.KeepTurns), strconv.Itoa(c.PinBytes), strconv.Itoa(c.ElideMinBytes),
		strconv.FormatInt(c.SummaryTokens, 10), strconv.FormatInt(c.TailTokens, 10), strconv.FormatInt(c.RoundMarginTokens, 10), strconv.Itoa(c.KeepRounds))
	if inst.CompactTargetPercent != defaultCompactTargetPercent {
		w("compact_target", strconv.Itoa(inst.CompactTargetPercent))
	}
	if inst.CompactReserveTokens != defaultCompactReserveTokens {
		w("compact_reserve", strconv.FormatInt(inst.CompactReserveTokens, 10))
	}
	w(append([]string{"supersede", strconv.Itoa(inst.SupersedeBatchBytes)}, inst.SupersededReads...)...)
	if inst.LaneRule != harness.LaneRuleNear || inst.ChatletLaneRule != harness.LaneRuleNear {
		w("lanes", inst.LaneRule, inst.ChatletLaneRule)
	}
	if inst.ElapsedStep > 0 {
		w("elapsed", inst.ElapsedStep.String())
	}
	if inst.Clock {
		if spec := lookupTool(clockToolName); spec != nil {
			w("clock", string(spec.params))
		}
	}
	if b := inst.TurnBudget; b > 0 {
		w("turn_budget", b.String())
	}
	if n := inst.RoundsStep; n > 0 {
		w("rounds_step", strconv.Itoa(n))
	}
	if n := inst.CutRetries; n > 0 {
		w("cut_retries", strconv.Itoa(n))
	}
	if n := inst.MaxDirectTools; n > 0 && n != maxDirectTools {
		w("max_direct_tools", strconv.Itoa(n))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// defaultProfileId names the built-in default profile.
const defaultProfileId = "default"

// ToolModeSequential and ToolModeParallelReads are the tool execution modes
// selectable by ProfileT.ToolMode.
const (
	ToolModeSequential    = "sequential"
	ToolModeParallelReads = "parallel-reads"
)

// NewProfileRegistry builds a validated [*harness.Registry] of [ProfileT]
// entries containing ps in order. Each profile must pass [ProfileT.Validate]
// and carry a distinct Id.
func NewProfileRegistry(ps ...ProfileT) (reg *harness.Registry[ProfileT], err error) {
	if len(ps) == 0 {
		return nil, eb.Build().Errorf("chat: NewProfileRegistry requires at least one profile")
	}
	reg = &harness.Registry[ProfileT]{}
	for _, p := range ps {
		if err = p.Validate(); err != nil {
			return nil, err
		}
		if err = reg.Add(p.Id, p); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

// ProfilesMountKey is the mount-value key under which a host hands a custom
// *harness.Registry[ProfileT] to mounted chat windows (ADR-0335 §SD1).
type ProfilesMountKey struct{}

// ProfilesOf returns the profile registry handed to ctx under
// ProfilesMountKey, or the compiled default registry when none was handed.
func ProfilesOf(ctx app.MountContextI) (reg *harness.Registry[ProfileT]) {
	reg, _ = mountedProfiles(ctx)
	return
}

// mountedProfiles is ProfilesOf also reporting whether ctx carried an explicit
// registry from the host.
func mountedProfiles(ctx app.MountContextI) (reg *harness.Registry[ProfileT], handed bool) {
	if ctx != nil {
		if r, ok := ctx.MountValue(ProfilesMountKey{}).(*harness.Registry[ProfileT]); ok && r != nil {
			return r, true
		}
	}
	return profiles(), false
}

// DefaultProfile returns a fresh copy of the compiled default harness profile
// so an integrating host can derive custom profiles without hand-populating
// every built-in field.
func DefaultProfile() (p ProfileT) {
	p = defaultProfile()
	p.Tools = slices.Clone(p.Tools)
	p.Inject = slices.Clone(p.Inject)
	p.Configure = slices.Clone(p.Configure)
	p.Recover = slices.Clone(p.Recover)
	p.Stop = slices.Clone(p.Stop)
	p.SupersededReads = slices.Clone(p.SupersededReads)
	return
}

// defaultProfile is the compile-date constants as one value, with the
// limits the BOXER_CHAT_* variables resolve to.
// defaultCompactTargetPercent is the built-in profile's compaction target:
// half the context, against a trigger at 70%, so one compaction buys a
// fifth of the context in room. A pick, not a measurement.
const defaultCompactTargetPercent = 50

// defaultCompactReserveTokens is the built-in profile's reserve: what the
// trigger leaves of the context for the answer at the least, where the
// share of the room over the fixed part would leave less. A pick, not a
// measurement.
const defaultCompactReserveTokens = 4096

func defaultProfile() (p ProfileT) {
	s := turnSeamsNow()
	mode, _ := s.toolMode.Get()
	p = ProfileT{Id: defaultProfileId, PromptBook: promptBookId,
		Inject: s.inject.Names(), Configure: s.configure.Names(), Recover: s.recover.Names(), ToolMode: mode, Stop: s.stop.Names(),
		PixelsMax: PixelsMaxEnv.Get(), PixelsLocalRequired: PixelsLocalRequiredEnv.Get(),
		CallWait: CallWaitEnv.Get(), PendingMax: PendingMaxEnv.Get(), WakesMax: int(WakesMaxEnv.Get()),
		ElapsedStep:      ElapsedStepEnv.Get(),
		Clock:            ClockEnv.Get(),
		TurnBudget:       TurnBudgetEnv.Get(),
		RoundsStep:       int(RoundsStepEnv.Get()),
		CutRetries:       int(max(CutRetriesEnv.Get(), 0)),
		ImageBudgetBytes: ImageBudgetBytes.Get(), ImageBudgetCount: ImageBudgetCount.Get(), ImageMaxPixels: ImageMaxPixels.Get(),
		Compact:               projection.Constants{KeepTurns: 2, KeepRounds: 2, PinBytes: 4096, ElideMinBytes: 512, SummaryTokens: 1024, TailTokens: 2048, RoundMarginTokens: 1024},
		CompactTriggerPercent: 70, CompactTargetPercent: defaultCompactTargetPercent, CompactContextFloor: 16384, CompactReserveTokens: defaultCompactReserveTokens, AnchorCadence: headstore.DefaultCadence(),
		SupersededReads:     []string{"get_state", "get_view", "get_kernel", "list_panes", "list_windows", "query_windows", "describe_app", "artefact_read", "artefact_outline", "artefact_lint", "artefact_images"},
		SupersedeBatchBytes: 16 << 10,
		LaneRule:            laneRuleOf(LaneRuleEnv.Get()), ChatletLaneRule: laneRuleOf(ChatletLaneRuleEnv.Get()),
		SubrunsMax: 2, SubrunsTotalMax: 12, SubrunRoundsMax: 8, SubrunTokensMax: 200000, SubrunBriefBytes: 8 << 10, SubrunResultBytes: 8 << 10, SubrunDepth: 1}
	// One round would be the last, with no tools at all.
	p.RoundsMin = max(int(RoundsMinEnv.Get()), 2)
	p.RoundsMax = max(int(RoundsMaxEnv.Get()), p.RoundsMin)
	for i := range coordinatorTools {
		p.Tools = append(p.Tools, coordinatorTools[i].name)
	}
	return
}

// The limits on calls and on what outlives them (ADR-0358). Each is a limit
// of the profile, so changing one changes the fingerprint, and a run started
// under another value resumes read-only.
var (
	CallWaitEnv = env.NewDuration(env.Spec{
		Name:        "BOXER_CHAT_CALL_WAIT",
		Default:     "10s",
		Description: "how long a chat's tool call waits for its operation to settle, when it does not wait on the person; after that an asynchronous operation is followed in the background and any other reports the phase it reached (ADR-0358)",
		Category:    env.CategoryE("boxer-chat"),
	})
	PendingMaxEnv = env.NewDuration(env.Spec{
		Name:        "BOXER_CHAT_PENDING_MAX",
		Default:     "1h",
		Description: "how long a chat follows an asynchronous operation in the background before it records that no end was seen (ADR-0358)",
		Category:    env.CategoryE("boxer-chat"),
	})
	WakesMaxEnv = env.NewInt(env.Spec{
		Name:        "BOXER_CHAT_WAKES_MAX",
		Default:     "4",
		Description: "how many turns finished background work may start in a chat since the person last spoke; past it, results wait for their next message, and 0 means they always do (ADR-0358)",
		Category:    env.CategoryE("boxer-chat"),
	})
)

// The lane rules the profile selects (ADR-0410 §SD7): limits the person
// cannot move, resolved from these variables. An id no rule is registered
// under leaves the window offering no model, and says which ids are.
var (
	LaneRuleEnv = env.NewString(env.Spec{
		Name:        "BOXER_CHAT_LANE_RULE",
		Default:     harness.LaneRuleNear,
		Description: "the lane rule a plain chat chooses each model call's lane by, near or far, when nothing pins one (ADR-0410): near, far-turns, far-plans (far plans, near carries out the sub-runs), near-asks-far (near works, far is consulted and verifies), or the id of a rule the host registered; an id no rule is registered under leaves the window offering no model",
		Category:    env.CategoryE("boxer-chat"),
	})
	ChatletLaneRuleEnv = env.NewString(env.Spec{
		Name:        "BOXER_CHATLET_LANE_RULE",
		Default:     harness.LaneRuleNear,
		Description: "the lane rule a chatlet chooses each model call's lane by when its document and the person pin none (ADR-0410): near, far-turns, far-plans, near-asks-far, or the id of a rule the host registered",
		Category:    env.CategoryE("boxer-chat"),
	})
)

// laneRuleOf is a variable's rule id, trimmed; empty is near.
func laneRuleOf(s string) string {
	if s = strings.TrimSpace(s); s == "" {
		return harness.LaneRuleNear
	}
	return s
}

// ProfileEnv selects the harness profile a chat runs under from the registry
// in force (ADR-0310, ADR-0335 §SD2).
var ProfileEnv = env.NewString(env.Spec{
	Name:        "BOXER_CHAT_PROFILE",
	Default:     defaultProfileId,
	Description: "the harness profile id a chat runs under from the registry in force (ADR-0310, ADR-0335); default is the compiled profile, and an integrating host may supply additional profiles through ProfilesMountKey",
	Category:    env.CategoryE("boxer-chat"),
})

// profiles is the compiled default registry: built once, every profile
// validated; a profile that does not validate is a programming error.
var profiles = sync.OnceValue(func() (r *harness.Registry[ProfileT]) {
	// A lane rule registers before the profile that may select it is
	// built, never during a run (ADR-0410 §SD7).
	harness.FreezeLaneRules()
	r = &harness.Registry[ProfileT]{}
	for _, p := range []ProfileT{defaultProfile()} {
		if err := p.Validate(); err != nil {
			panic("chat: the harness profile " + p.Id + " does not validate: " + err.Error())
		}
		if err := r.Add(p.Id, p); err != nil {
			panic("chat: " + err.Error())
		}
		harness.PublishProfile(harness.ProfileRow{App: string(ManifestId), Id: p.Id, Fingerprint: p.Fingerprint(), Fields: p.fields()})
	}
	return
})

// validateAndPublishProfiles checks every profile in reg and publishes each
// to keelson('harness_profiles') (ADR-0335 §SD1, §SD3).
func validateAndPublishProfiles(reg *harness.Registry[ProfileT]) (err error) {
	if reg == nil {
		return eb.Build().Errorf("chat: nil harness profile registry")
	}
	ids := reg.Ids()
	if len(ids) == 0 {
		return eb.Build().Errorf("chat: the mounted harness profile registry holds no profiles")
	}
	for _, id := range ids {
		p, _ := reg.Lookup(id)
		if p.Id != id {
			return eb.Build().Str("key", id).Str("profile_id", p.Id).Errorf("chat: harness profile id does not match its registry key")
		}
		if err = p.Validate(); err != nil {
			return eb.Build().Str("profile", id).Errorf("chat: harness profile does not validate: %w", err)
		}
	}
	for _, id := range ids {
		p, _ := reg.Lookup(id)
		harness.PublishProfile(harness.ProfileRow{App: string(ManifestId), Id: p.Id, Fingerprint: p.Fingerprint(), Fields: p.fields()})
	}
	return nil
}

// selectedProfileId chooses the profile id for a window: an explicit
// BOXER_CHAT_PROFILE takes precedence over a preset's Profile, which in turn
// overrides the default profile id.
func selectedProfileId(preset *Preset) string {
	if raw, set := ProfileEnv.Lookup(); set {
		if id := strings.TrimSpace(raw); id != "" {
			return id
		}
	}
	if v := strings.TrimSpace(ProfileEnv.Get()); v != "" && v != defaultProfileId {
		return v
	}
	if preset != nil && preset.Profile != "" {
		return preset.Profile
	}
	return defaultProfileId
}

// resolveProfileIn looks up id in reg (or the compiled registry when reg is
// nil), returning a clear error naming the registered ids when id is absent
// (ADR-0335 §SD2).
func resolveProfileIn(reg *harness.Registry[ProfileT], id string) (p ProfileT, err error) {
	compiled := profiles()
	if reg == nil {
		reg = compiled
	}
	if t := profileForTest.Load(); t != nil && reg == compiled {
		return *t, nil
	}
	if id == "" {
		id = defaultProfileId
	}
	var ok bool
	if p, ok = reg.Lookup(id); ok {
		return p, nil
	}
	return p, eb.Build().Str("profile", id).Strs("available", reg.Ids()).Errorf("no harness profile %q is registered (available: %s)", id, strings.Join(reg.Ids(), ", ")) //boxer:lint disable=CS013 reason="operator-facing startup error shown directly in chat UI must name the requested and registered profile ids"
}

// profileRef is what the run's profile is recorded as on a call's row: the
// id with the fingerprint's first twelve hex digits, and the route the
// profile names.
func (inst *coordinator) profileRef() (profile string, route string) {
	inst.mu.Lock()
	p, fp := inst.profile, inst.fingerprint
	inst.mu.Unlock()
	if p.Id == "" {
		return "", ""
	}
	return p.Id + "@" + clip(fp, 12), ""
}

// fields is the profile as the harness_profiles table shows it: every
// constant by name.
func (inst ProfileT) fields() map[string]string {
	c := inst.Compact
	return map[string]string{
		"prompt_book": inst.PromptBook, "prose_digest": inst.ProseDigest(), "tools": strings.Join(inst.Tools, ","),
		"inject": strings.Join(inst.Inject, ","), "configure": strings.Join(inst.Configure, ","), "recover": strings.Join(inst.Recover, ","),
		"tool_mode": inst.ToolMode, "stop": strings.Join(inst.Stop, ","), "lane_rule": inst.LaneRule, "chatlet_lane_rule": inst.ChatletLaneRule,
		"rounds_min": strconv.Itoa(inst.RoundsMin), "rounds_max": strconv.Itoa(inst.RoundsMax),
		"pixels_max": inst.PixelsMax, "pixels_local_required": strconv.FormatBool(inst.PixelsLocalRequired),
		"image_budget_bytes": strconv.FormatInt(inst.ImageBudgetBytes, 10), "image_budget_count": strconv.FormatInt(inst.ImageBudgetCount, 10), "image_max_pixels": strconv.FormatInt(inst.ImageMaxPixels, 10),
		"compact_trigger_percent": strconv.Itoa(inst.CompactTriggerPercent), "compact_target_percent": strconv.Itoa(inst.CompactTargetPercent), "compact_context_floor": strconv.FormatInt(inst.CompactContextFloor, 10), "compact_reserve_tokens": strconv.FormatInt(inst.CompactReserveTokens, 10),
		"compact_keep_turns": strconv.Itoa(c.KeepTurns), "compact_keep_rounds": strconv.Itoa(c.KeepRounds), "compact_pin_bytes": strconv.Itoa(c.PinBytes), "compact_elide_min_bytes": strconv.Itoa(c.ElideMinBytes),
		"compact_summary_tokens": strconv.FormatInt(c.SummaryTokens, 10), "compact_tail_tokens": strconv.FormatInt(c.TailTokens, 10), "compact_round_margin_tokens": strconv.FormatInt(c.RoundMarginTokens, 10),
		"anchor_cadence": inst.AnchorCadence.String(),
		"call_wait":      inst.CallWait.String(), "pending_max": inst.PendingMax.String(), "wakes_max": strconv.Itoa(inst.WakesMax),
		"elapsed_step": inst.ElapsedStep.String(), "clock": strconv.FormatBool(inst.Clock), "turn_budget": inst.TurnBudget.String(), "rounds_step": strconv.Itoa(inst.RoundsStep),
		"cut_retries":      strconv.Itoa(inst.CutRetries),
		"max_direct_tools": strconv.Itoa(inst.maxDirectTools()),
		"subruns_max":      strconv.Itoa(inst.SubrunsMax), "subruns_total_max": strconv.Itoa(inst.SubrunsTotalMax), "subrun_rounds_max": strconv.Itoa(inst.SubrunRoundsMax), "subrun_tokens_max": strconv.FormatInt(inst.SubrunTokensMax, 10),
		"subrun_brief_bytes": strconv.Itoa(inst.SubrunBriefBytes), "subrun_result_bytes": strconv.Itoa(inst.SubrunResultBytes), "subrun_depth": strconv.Itoa(inst.SubrunDepth),
	}
}

// profileForTest, when set, is the profile profileNow returns
// (setProfileForTest).
var profileForTest atomic.Pointer[ProfileT]

// profileNow is the profile the selector names in the compiled registry,
// falling back to default when the name is not in the compiled registry.
func profileNow() (p ProfileT) {
	if t := profileForTest.Load(); t != nil {
		return *t
	}
	p, ok := profiles().Lookup(ProfileEnv.Get())
	if !ok {
		p, _ = profiles().Lookup(defaultProfileId)
	}
	return
}

// logProfile logs the profile a chat runs under and its fingerprint, once
// per process, on the first turn; the call rows carry the same reference.
var logProfile = sync.OnceFunc(func() {
	p := profileNow()
	log.Debug().Str("profile", p.Id).Str("fingerprint", p.Fingerprint()).Str("prompts", promptFingerprint()).Msg("chat: harness profile")
})
