package harness

import (
	"strconv"
	"strings"
	"sync"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Lane rules (ADR-0410 (proposed) §SD7): which lane — near or far — a model
// call goes to when nothing pins one. A rule is registered by id in the
// registry shape (duplicates refused, order irrelevant), from a host's
// wiring site, before the harness first builds its profile; the profile
// selects one rule for the plain chat and one for chatlets. A rule answers
// one lane and a line of reason, and may answer only a lane that is
// configured and clears the call's label: CheckLaneAnswer refuses anything
// else, and an error is a refusal (ADR-0310 §SD1).

// The built-in rules.
const (
	// LaneRuleNear always answers near: a host behaves as it did with one
	// provider. The default for both window kinds.
	LaneRuleNear = "near"
	// LaneRuleFarTurns answers far for turns and sub-runs when far is
	// configured and clears the call, near otherwise; titles and summaries
	// always go to near.
	LaneRuleFarTurns = "far-turns"
)

// The lane ids, as llm.RouteNear and llm.RouteFar spell them; kept here so
// a rule needs no import of the model service.
const (
	laneNear = "near"
	laneFar  = "far"
)

// LaneView is one lane as a rule sees it.
type LaneView struct {
	Id           string
	Configured   bool
	Model        string
	EndpointHost string
	Local        bool
	Trusted      bool
	// ContextTokens is the lane's context size, 0 unknown.
	ContextTokens int64
	// Clears says the lane's wall admits the call's label.
	Clears bool
}

// LaneLabel is the call's label as a rule sees it: the TLP tier
// (agentrun.TierE's ordinal), whether it derives from sealed data, and
// whether the conversation has read untrusted content.
type LaneLabel struct {
	Tier     uint8
	Confined bool
	Tainted  bool
}

// LaneQuestion is what a rule is asked about one call. It carries no pin:
// a rule is consulted only when nothing is pinned.
type LaneQuestion struct {
	// Purpose is the call's purpose as its row spells it: chat/turn,
	// chat/title, chat/summariser, chat/subrun.
	Purpose string
	// App is the window's app id; Chatlet says the window is a chatlet.
	App     string
	Chatlet bool
	// Depth is 0 for the conversation, 1 for a sub-run.
	Depth int
	Label LaneLabel
	// Lanes are the host's lanes, near first.
	Lanes []LaneView
	// Previous is the lane the conversation's previous turn used, empty
	// before its first.
	Previous string
}

// Lane is the view of the lane id names.
func (inst LaneQuestion) Lane(id string) (l LaneView, ok bool) {
	for _, v := range inst.Lanes {
		if v.Id == id {
			return v, true
		}
	}
	return
}

// LaneAnswer is a rule's answer: a lane, and one line of why.
type LaneAnswer struct {
	Lane   string
	Reason string
}

// LaneRuleT is a lane rule.
type LaneRuleT func(q LaneQuestion) (a LaneAnswer, err error)

// LaneProblemE is why an answer names a lane the call may not go to.
type LaneProblemE uint8

const (
	LaneProblemNone LaneProblemE = iota
	// LaneProblemUnknown: no lane has the name.
	LaneProblemUnknown
	// LaneProblemUnconfigured: the host does not configure the lane.
	LaneProblemUnconfigured
	// LaneProblemWall: the lane's wall does not admit the call's label.
	LaneProblemWall
)

// LaneAnswerError is an answer CheckLaneAnswer refused: the lane and why.
type LaneAnswerError struct {
	Lane    string
	Problem LaneProblemE
}

func (inst *LaneAnswerError) Error() string {
	switch inst.Problem {
	case LaneProblemUnknown:
		return "no lane is named " + strconv.Quote(inst.Lane)
	case LaneProblemUnconfigured:
		return "the " + inst.Lane + " lane is not configured"
	case LaneProblemWall:
		return "the " + inst.Lane + " lane's wall does not admit the call's label"
	}
	return "the " + inst.Lane + " lane"
}

// CheckLaneAnswer refuses an answer outside the lanes that are configured
// and clear the call's label, with a *LaneAnswerError.
func CheckLaneAnswer(q LaneQuestion, a LaneAnswer) (err error) {
	l, ok := q.Lane(a.Lane)
	switch {
	case !ok:
		return &LaneAnswerError{Lane: a.Lane, Problem: LaneProblemUnknown}
	case !l.Configured:
		return &LaneAnswerError{Lane: a.Lane, Problem: LaneProblemUnconfigured}
	case !l.Clears:
		return &LaneAnswerError{Lane: a.Lane, Problem: LaneProblemWall}
	}
	return
}

var laneRules = struct {
	mu     sync.Mutex
	reg    Registry[LaneRuleT]
	frozen bool
}{}

func init() {
	builtIn := []struct {
		id   string
		rule LaneRuleT
	}{{LaneRuleNear, ruleNear}, {LaneRuleFarTurns, ruleFarTurns}}
	for _, b := range builtIn {
		if err := laneRules.reg.Add(b.id, b.rule); err != nil {
			panic("harness: " + err.Error())
		}
	}
}

// RegisterLaneRule registers a lane rule by id. A duplicate id is refused,
// and so is a registration once the rules are frozen, which the harness does
// when it first builds its profile: a rule cannot appear in the middle of a
// run.
func RegisterLaneRule(id string, rule LaneRuleT) (err error) {
	if strings.TrimSpace(id) == "" || rule == nil {
		return eb.Build().Str("id", id).Errorf("a lane rule needs an id and a function")
	}
	laneRules.mu.Lock()
	defer laneRules.mu.Unlock()
	if laneRules.frozen {
		return eb.Build().Str("id", id).Errorf("lane rules are registered before the harness builds its profile; it has")
	}
	return laneRules.reg.Add(id, rule)
}

// FreezeLaneRules ends registration. The harness calls it when it builds
// its profile.
func FreezeLaneRules() {
	laneRules.mu.Lock()
	laneRules.frozen = true
	laneRules.mu.Unlock()
}

// LookupLaneRule is the rule registered under id.
func LookupLaneRule(id string) (rule LaneRuleT, ok bool) {
	laneRules.mu.Lock()
	defer laneRules.mu.Unlock()
	return laneRules.reg.Lookup(id)
}

// LaneRuleIds are the registered ids, sorted.
func LaneRuleIds() (ids []string) {
	laneRules.mu.Lock()
	defer laneRules.mu.Unlock()
	return laneRules.reg.Ids()
}

func ruleNear(LaneQuestion) (a LaneAnswer, err error) {
	return LaneAnswer{Lane: laneNear, Reason: "the near rule"}, nil
}

func ruleFarTurns(q LaneQuestion) (a LaneAnswer, err error) {
	if q.Purpose != "chat/turn" && q.Purpose != "chat/subrun" {
		return LaneAnswer{Lane: laneNear, Reason: "a side call goes to near"}, nil
	}
	far, ok := q.Lane(laneFar)
	switch {
	case !ok || !far.Configured:
		return LaneAnswer{Lane: laneNear, Reason: "far is not configured"}, nil
	case !far.Clears:
		return LaneAnswer{Lane: laneNear, Reason: "far does not clear the call's label"}, nil
	}
	return LaneAnswer{Lane: laneFar, Reason: "a turn goes to far"}, nil
}
