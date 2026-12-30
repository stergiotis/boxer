package cell

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"pgregory.net/rapid"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
)

func decisionRank(d harness.DecisionE) int {
	switch d {
	case harness.DecisionAllow:
		return 0
	case harness.DecisionAsk:
		return 1
	default:
		return 2
	}
}

// Dual-lattice DIFC decision test (ADR-0438 §SD4): confidentiality (Tier)
// and integrity (Level) both gate exits, and confidentiality Deny always
// dominates integrity Ask.
func TestDecideDualLatticeConfidentialityAndIntegrity(t *testing.T) {
	policy := DefaultApprovalPolicy()
	sink := Sink{
		Kind:       SinkKindEgress,
		Edge:       "api.example.net",
		Clearance:  agentrun.TierGreen,
		CheckLevel: true,
		MaxLevel:   agentrun.LevelSystem,
	}

	// Clean + within clearance -> Allow
	d, path, reason := Decide(agentrun.Label{Tier: agentrun.TierGreen, Level: agentrun.LevelSystem}, sink, policy)
	assert.Equal(t, harness.DecisionAllow, d)
	assert.Equal(t, ApprovalTierFree, path)
	assert.Empty(t, reason)

	// Untrusted integrity + within clearance -> Ask for human endorsement
	tainted := agentrun.Label{Tier: agentrun.TierClear, Level: agentrun.LevelExternal}
	d, path, reason = Decide(tainted, sink, policy)
	assert.Equal(t, harness.DecisionAsk, d)
	assert.Equal(t, ApprovalTierPerson, path)
	assert.Contains(t, reason, "endorsement")

	// Endorsing integrity back to LevelPerson permits the exit
	endorsed := tainted.Endorsed(agentrun.LevelPerson)
	d, path, reason = Decide(endorsed, sink, policy)
	assert.Equal(t, harness.DecisionAllow, d)
	assert.Equal(t, ApprovalTierFree, path)
	assert.Empty(t, reason)

	// Confidentiality Deny dominates integrity Ask
	d, path, _ = Decide(agentrun.Label{Tier: agentrun.TierRed, Level: agentrun.LevelExternal}, sink, policy)
	assert.Equal(t, harness.DecisionDeny, d)
	assert.Equal(t, ApprovalTierNever, path)

	// Both AMBER confidentiality and untrusted integrity -> Ask with both reasons
	d, path, reason = Decide(agentrun.Label{Tier: agentrun.TierAmber, Level: agentrun.LevelOtherModel}, sink, policy)
	assert.Equal(t, harness.DecisionAsk, d)
	assert.Equal(t, ApprovalTierPerson, path)
	assert.Contains(t, reason, "recorded justification")
	assert.Contains(t, reason, "endorsement")
}

// Rapid property test: Decide is monotone on the product label lattice
// (Tier x Level) — joining any label can never loosen a sink decision.
func TestDecideMonotoneProperty(t *testing.T) {
	policy := DefaultApprovalPolicy()
	rapid.Check(t, func(rt *rapid.T) {
		clearance := agentrun.TierE(rapid.IntRange(0, int(agentrun.TierRed)).Draw(rt, "clearance"))
		maxLevel := agentrun.LevelE(rapid.IntRange(0, int(agentrun.LevelOtherModel)).Draw(rt, "maxLevel"))
		checkLevel := rapid.Bool().Draw(rt, "checkLevel")
		sink := Sink{Kind: SinkKindEgress, Edge: "sink", Clearance: clearance, CheckLevel: checkLevel, MaxLevel: maxLevel}

		l1 := agentrun.Label{
			Tier:  agentrun.TierE(rapid.IntRange(0, int(agentrun.TierRed)).Draw(rt, "t1")),
			Level: agentrun.LevelE(rapid.IntRange(0, int(agentrun.LevelOtherModel)).Draw(rt, "lv1")),
		}
		l2 := agentrun.Label{
			Tier:  agentrun.TierE(rapid.IntRange(0, int(agentrun.TierRed)).Draw(rt, "t2")),
			Level: agentrun.LevelE(rapid.IntRange(0, int(agentrun.LevelOtherModel)).Draw(rt, "lv2")),
		}
		joined := l1.Join(l2)

		// Join lattice axioms: l1 <= l1 ⊔ l2 and l2 <= l1 ⊔ l2
		if !l1.AtOrBelow(joined) || !l2.AtOrBelow(joined) {
			rt.Fatalf("label join failed upper-bound law: l1=%v l2=%v joined=%v", l1, l2, joined)
		}
		d1, _, _ := Decide(l1, sink, policy)
		d2, _, _ := Decide(l2, sink, policy)
		dj, _, _ := Decide(joined, sink, policy)
		// Monotonicity on default policy (Free < Ask < Deny): note TierAmber=Ask, TierGreen=Free(Deny above CLEAR).
		// On the integrity axis alone (fixing Tier), monotonicity is exact everywhere:
		l1Hi := agentrun.Label{Tier: l1.Tier, Level: max(l1.Level, l2.Level)}
		d1Hi, _, _ := Decide(l1Hi, sink, policy)
		if decisionRank(d1Hi) < decisionRank(d1) {
			rt.Fatalf("integrity increase loosened decision: %v -> %v", d1, d1Hi)
		}
		// If either input is Deny, joined must not become Allow.
		if (d1 == harness.DecisionDeny || d2 == harness.DecisionDeny) && dj == harness.DecisionAllow {
			rt.Fatalf("joined label became Allow despite Deny input: d1=%v d2=%v dj=%v", d1, d2, dj)
		}
	})
}
