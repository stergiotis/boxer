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

// The built-in rules. Each but near answers far only when far is configured
// and clears the call, and near otherwise, saying which; titles always go
// to near. A rule is not asked about a summary, which goes to the lane of
// the turn whose request it extends.
const (
	// LaneRuleNear always answers near: a host behaves as it did with one
	// provider. The default for both window kinds.
	LaneRuleNear = "near"
	// LaneRuleFarTurns answers far for the conversation's turns and for its
	// sub-runs of the working and the consulting kind; a verifying sub-run
	// goes to the lane its conversation's turn is not on.
	LaneRuleFarTurns = "far-turns"
	// LaneRuleFarPlans has far plan and near carry out: the turns and the
	// consults go to far, the working sub-runs to near, a verifier to the
	// lane the turn is not on.
	LaneRuleFarPlans = "far-plans"
	// LaneRuleNearAsksFar has near do the work and ask far: the turns and
	// the working sub-runs go to near, a consult to far, a verifier to the
	// lane the turn is not on.
	LaneRuleNearAsksFar = "near-asks-far"
)

// The purposes a rule is asked about, as the call rows spell them.
const (
	LanePurposeTurn    = "chat/turn"
	LanePurposeSubrun  = "chat/subrun"
	LanePurposeConsult = "chat/consult"
	LanePurposeVerify  = "chat/verify"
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
	// Streams is how many calls the lane carries at once, 0 for no limit.
	Streams int32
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
	// chat/title, and for a sub-run by its kind chat/subrun, chat/consult
	// or chat/verify.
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
	// Turn is, for a sub-run, the lane of the turn that started it; empty
	// for the conversation's own calls.
	Turn string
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
	}{{LaneRuleNear, ruleNear}, {LaneRuleFarTurns, ruleFarTurns}, {LaneRuleFarPlans, ruleFarPlans}, {LaneRuleNearAsksFar, ruleNearAsksFar}}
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

// farOrNear answers far for a call of what when far is configured and
// clears it, near otherwise, saying which.
func farOrNear(q LaneQuestion, what string) LaneAnswer {
	far, ok := q.Lane(laneFar)
	switch {
	case !ok || !far.Configured:
		return LaneAnswer{Lane: laneNear, Reason: "far is not configured"}
	case !far.Clears:
		return LaneAnswer{Lane: laneNear, Reason: "far does not clear the call's label"}
	}
	return LaneAnswer{Lane: laneFar, Reason: what + " goes to far"}
}

// verifierLane answers the lane the conversation's turn is not on, so the
// checker is another model than the one whose work it checks; the turn's
// own lane when the other is not configured or does not clear the call.
func verifierLane(q LaneQuestion) LaneAnswer {
	turn := q.Turn
	if turn == "" {
		turn = laneNear
	}
	other := laneFar
	if turn == laneFar {
		other = laneNear
	}
	l, ok := q.Lane(other)
	if ok && l.Configured && l.Clears {
		return LaneAnswer{Lane: other, Reason: "a verifier goes to the lane its conversation's turn is not on"}
	}
	why := "the " + other + " lane is not configured"
	if ok && l.Configured {
		why = "the " + other + " lane does not clear the call's label"
	}
	if t, known := q.Lane(turn); known && t.Configured && t.Clears {
		return LaneAnswer{Lane: turn, Reason: "a verifier would go to the other lane; " + why}
	}
	return LaneAnswer{Lane: laneNear, Reason: "a verifier would go to the other lane; " + why}
}

func ruleFarTurns(q LaneQuestion) (a LaneAnswer, err error) {
	switch q.Purpose {
	case LanePurposeTurn:
		return farOrNear(q, "a turn"), nil
	case LanePurposeSubrun:
		return farOrNear(q, "a sub-run"), nil
	case LanePurposeConsult:
		return farOrNear(q, "a consult"), nil
	case LanePurposeVerify:
		return verifierLane(q), nil
	}
	return LaneAnswer{Lane: laneNear, Reason: "a side call goes to near"}, nil
}

func ruleFarPlans(q LaneQuestion) (a LaneAnswer, err error) {
	switch q.Purpose {
	case LanePurposeTurn:
		return farOrNear(q, "a turn"), nil
	case LanePurposeConsult:
		return farOrNear(q, "a consult"), nil
	case LanePurposeSubrun:
		return LaneAnswer{Lane: laneNear, Reason: "a working sub-run goes to near"}, nil
	case LanePurposeVerify:
		return verifierLane(q), nil
	}
	return LaneAnswer{Lane: laneNear, Reason: "a side call goes to near"}, nil
}

func ruleNearAsksFar(q LaneQuestion) (a LaneAnswer, err error) {
	switch q.Purpose {
	case LanePurposeConsult:
		return farOrNear(q, "a consult"), nil
	case LanePurposeVerify:
		return verifierLane(q), nil
	case LanePurposeTurn:
		return LaneAnswer{Lane: laneNear, Reason: "a turn goes to near"}, nil
	case LanePurposeSubrun:
		return LaneAnswer{Lane: laneNear, Reason: "a working sub-run goes to near"}, nil
	}
	return LaneAnswer{Lane: laneNear, Reason: "a side call goes to near"}, nil
}
