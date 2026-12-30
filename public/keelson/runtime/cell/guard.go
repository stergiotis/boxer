package cell

import (
	"encoding/json/v2"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ApprovalTierE is the approval path for an exit above a sink's clearance
// (ADR-0312 §SD3).
type ApprovalTierE uint8

const (
	// ApprovalTierFree: the exit needs no approval. Above a clearance it
	// opens nothing: the clearance is a ceiling, and a mapping to free
	// there is a declaration error the guard refuses.
	ApprovalTierFree ApprovalTierE = iota
	// ApprovalTierPerson: the person approves with a recorded justification.
	ApprovalTierPerson
	// ApprovalTierOrganisation: an organisation approver approves.
	ApprovalTierOrganisation
	// ApprovalTierNever: the exit is refused whoever asks.
	ApprovalTierNever
)

var approvalNames = []string{"free", "person", "organisation", "never"}

func (inst ApprovalTierE) String() (s string) {
	if int(inst) < len(approvalNames) {
		return approvalNames[inst]
	}
	return "unknown"
}

// ParseApprovalTier is the tier a name spells.
func ParseApprovalTier(s string) (t ApprovalTierE, ok bool) {
	for i, n := range approvalNames {
		if strings.EqualFold(n, strings.TrimSpace(s)) {
			return ApprovalTierE(i), true
		}
	}
	return
}

// ApprovalPolicy maps a payload's tier to the approval path an exit above
// the sink's clearance follows.
type ApprovalPolicy map[agentrun.TierE]ApprovalTierE

// DefaultApprovalsSpec is the shipped mapping.
const DefaultApprovalsSpec = "CLEAR=free,GREEN=free,AMBER=person,AMBER+STRICT=organisation,RED=never"

// DefaultApprovalPolicy is the shipped mapping as a policy.
func DefaultApprovalPolicy() (p ApprovalPolicy) {
	p, _ = ParseApprovalPolicy(DefaultApprovalsSpec)
	return
}

// ParseApprovalPolicy reads "TIER=path" pairs; a tier not named maps to
// never, since a policy that forgets a tier must not open it.
func ParseApprovalPolicy(s string) (p ApprovalPolicy, err error) {
	p = ApprovalPolicy{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		tierName, pathName, found := strings.Cut(part, "=")
		if !found {
			err = eb.Build().Str("pair", part).Errorf("an approval pair is TIER=path")
			return
		}
		tier, ok := agentrun.ParseTier(strings.TrimSpace(tierName))
		if !ok {
			err = eb.Build().Str("tier", tierName).Errorf("no such TLP tier")
			return
		}
		path, ok := ParseApprovalTier(pathName)
		if !ok {
			err = eb.Build().Str("path", pathName).Errorf("no such approval path")
			return
		}
		p[tier] = path
	}
	return
}

// Path is the approval path for a tier; a tier the policy does not name
// is never.
func (inst ApprovalPolicy) Path(t agentrun.TierE) ApprovalTierE {
	if p, ok := inst[t]; ok {
		return p
	}
	return ApprovalTierNever
}

// Decide is the sink's guard (ADR-0312 §SD2, law L14): the clearance is a
// ceiling. A payload at or below it passes. Above it the approval path
// for the payload's tier decides: the person's path asks, and the exit
// goes only under an approval the sink verifies; every other path denies
// — never by policy, free because a free mapping above the ceiling opens
// nothing, organisation because no organisation approver is wired.
//
// deferred: the organisation path (ADR-0312 §SD3) needs an approver
// outside the host; until one is wired it denies, which is stricter than
// the ADR and recorded here.
//
// The decision is one of the harness's three (ADR-0310 §SD3); the guard
// only refuses or asks, it never widens what a caller may do.
func decideConfidentiality(tier agentrun.TierE, sink Sink, policy ApprovalPolicy) (d harness.DecisionE, path ApprovalTierE, reason string) {
	if tier <= sink.Clearance {
		return harness.DecisionAllow, ApprovalTierFree, ""
	}
	evalTier := func(t agentrun.TierE) (harness.DecisionE, ApprovalTierE, string) {
		where := t.String() + " content leaves by " + sink.Kind.String() + " " + sink.Edge + " (cleared " + sink.Clearance.String() + ")"
		switch p := policy.Path(t); p {
		case ApprovalTierFree:
			return harness.DecisionDeny, p, where + " only below the clearance: the policy maps " + t.String() + " to free, which opens nothing above it"
		case ApprovalTierPerson:
			return harness.DecisionAsk, p, where + " only with the person's recorded justification"
		case ApprovalTierOrganisation:
			return harness.DecisionDeny, p, where + " only with an organisation approver's decision, and no organisation path is wired"
		default:
			return harness.DecisionDeny, ApprovalTierNever, t.String() + " content never leaves by " + sink.Kind.String() + " " + sink.Edge + " (cleared " + sink.Clearance.String() + ")"
		}
	}
	// Evaluate the target tier first; if it already denies, keep its exact
	// path and reason. Otherwise verify monotonicity across every lower tier
	// above the clearance so a higher tier can never receive a looser verdict
	// than a lower tier blocked above the same clearance.
	d, path, reason = evalTier(tier)
	if d == harness.DecisionDeny {
		return d, path, reason
	}
	for mid := sink.Clearance + 1; mid < tier; mid++ {
		md, mp, mr := evalTier(mid)
		if md == harness.DecisionDeny {
			return md, mp, tier.String() + " content is blocked above " + sink.Clearance.String() + " because " + mr
		}
	}
	return d, path, reason
}

func Decide(label agentrun.Label, sink Sink, policy ApprovalPolicy) (d harness.DecisionE, tier ApprovalTierE, reason string) {
	confDecision, confPath, confReason := decideConfidentiality(label.Tier, sink, policy)
	if confDecision == harness.DecisionDeny {
		return confDecision, confPath, confReason
	}
	if sink.CheckLevel && label.Level > sink.MaxLevel {
		intReason := label.Level.String() + " integrity content requires the person's endorsement before leaving by " + sink.Kind.String() + " " + sink.Edge + " (max " + sink.MaxLevel.String() + ")"
		if confDecision == harness.DecisionAsk {
			return harness.DecisionAsk, ApprovalTierPerson, confReason + "; " + intReason
		}
		return harness.DecisionAsk, ApprovalTierPerson, intReason
	}
	return confDecision, confPath, confReason
}

// Approval is an exit above a channel's free tier that was approved: the
// body of the journal's approval entry (ADR-0308 §SD2, ADR-0312 §SD3),
// written before the exit leaves.
type Approval struct {
	// Channel is the sink kind and Edge the edge the exit crosses.
	Channel string `json:"channel"`
	Edge    string `json:"edge,omitempty"`
	// Tier is the payload's tier; Path the approval path taken.
	Tier string `json:"tier"`
	Path string `json:"path"`
	// Approver is who decided, as AgentGrant.DecidedBy names a decider:
	// "person" or the organisation approver's identity.
	Approver      string    `json:"approver"`
	Justification string    `json:"justification,omitempty"`
	At            time.Time `json:"at"`
	// Digest is the payload's content digest when the approver had one;
	// informational. The sink binds the approval to the request it saw
	// by its own digest, and the laws join on the entry's key.
	Digest string `json:"digest,omitempty"`
}

// Body is the approval as an entry body.
func (inst Approval) Body() (body string, err error) {
	b, err := json.Marshal(inst, json.Deterministic(true))
	if err != nil {
		err = eh.Errorf("encode approval: %w", err)
		return
	}
	return string(b), nil
}

// Record is the approval as the journal records it: an approval entry's
// record (ADR-0325 §SD1), the decision on the ledger and the
// justification and digest in the vault.
func (inst Approval) Record() *agentrun.Approval {
	return &agentrun.Approval{Channel: inst.Channel, Edge: inst.Edge, Tier: inst.Tier, Path: inst.Path, Approver: inst.Approver,
		Justification: inst.Justification, At: inst.At, Digest: inst.Digest}
}

// ParseApproval reads an approval entry's body.
func ParseApproval(body string) (a Approval, err error) {
	if err = json.Unmarshal([]byte(body), &a); err != nil {
		err = eh.Errorf("parse approval: %w", err)
	}
	return
}

// ApprovalKey is the key a resent exit carries for its approval entry
// (ADR-0312 §SD3): the run's id in decimal and the entry's ordinal,
// "<run>#<ordinal>", what the sink verifies against the journal. The laws
// join on the entry's id, which the exit's trail row carries.
func ApprovalKey(run uint64, ordinal uint32) string {
	return strconv.FormatUint(run, 10) + "#" + strconv.FormatUint(uint64(ordinal), 10)
}

// ParseApprovalKey is ApprovalKey's inverse; ok is false for anything
// else.
func ParseApprovalKey(key string) (run uint64, ordinal uint32, ok bool) {
	i := strings.LastIndexByte(key, '#')
	if i <= 0 || i == len(key)-1 {
		return
	}
	r, err := strconv.ParseUint(key[:i], 10, 64)
	if err != nil || r == 0 {
		return
	}
	n, err := strconv.ParseUint(key[i+1:], 10, 32)
	if err != nil || n == 0 {
		return
	}
	return r, uint32(n), true
}
